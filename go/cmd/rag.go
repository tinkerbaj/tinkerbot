package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"github.com/sashabaranov/go-openai"
)

// ── config ─────────────────────────────────────────────────────────────────

type RAGConfig struct {
	Enabled        bool   `json:"enabled"`
	DatabaseURL    string `json:"databaseURL"`
	OpenAIApiKey   string `json:"openaiApiKey"`
	EmbeddingURL   string `json:"embeddingURL"`   // default: http://localhost:11434/v1
	EmbeddingModel string `json:"embeddingModel"` // default: nomic-embed-text
	ChunkLines     int    `json:"chunkLines"`     // max lines per chunk (fallback), default: 80
	ChunkMinLines  int    `json:"chunkMinLines"`  // min lines before merging, default: 10
	OverlapLines   int    `json:"overlapLines"`   // overlap for generic chunks, default: 15
	TopK           int    `json:"topK"`           // initial retrieval count, default: 20
	FinalK         int    `json:"finalK"`         // after reranking, default: 6
	MaxContextTokens int  `json:"maxContextTokens"` // max tokens in formatted context, default: 4000
	VectorWeight   float64 `json:"vectorWeight"`  // weight for vector similarity, default: 0.5
	TextWeight     float64 `json:"textWeight"`    // weight for tsvector search, default: 0.3
	KeywordWeight  float64 `json:"keywordWeight"` // weight for keyword overlap, default: 0.2
	QueryExpansion bool   `json:"queryExpansion"` // enable multi-variant search, default: true
	Extensions     []string `json:"extensions"`
}

func (c *RAGConfig) applyDefaults() {
	if c.EmbeddingURL == "" {
		c.EmbeddingURL = "http://localhost:11434/v1"
	}
	if c.EmbeddingModel == "" {
		c.EmbeddingModel = "nomic-embed-text"
	}
	if c.ChunkLines == 0 {
		c.ChunkLines = 80
	}
	if c.ChunkMinLines == 0 {
		c.ChunkMinLines = 10
	}
	if c.OverlapLines == 0 {
		c.OverlapLines = 15
	}
	if c.TopK == 0 {
		c.TopK = 20
	}
	if c.FinalK == 0 {
		c.FinalK = 6
	}
	if c.MaxContextTokens == 0 {
		c.MaxContextTokens = 4000
	}
	if c.VectorWeight == 0 {
		c.VectorWeight = 0.5
	}
	if c.TextWeight == 0 {
		c.TextWeight = 0.3
	}
	if c.KeywordWeight == 0 && c.TextWeight > 0 {
		c.KeywordWeight = 0.2
	}
	if len(c.Extensions) == 0 {
		c.Extensions = []string{
			".go", ".py", ".ts", ".tsx", ".js", ".jsx",
			".rs", ".java", ".cpp", ".c", ".h", ".hpp",
			".rb", ".php", ".cs", ".swift", ".kt",
			".md", ".txt", ".sh", ".json", ".yaml", ".yml", ".toml",
		}
	}
}

// ── types ──────────────────────────────────────────────────────────────────

type Chunk struct {
	ID         string    `json:"id"`
	FilePath   string    `json:"filePath"`
	StartLine  int       `json:"startLine"`
	EndLine    int       `json:"endLine"`
	Text       string    `json:"text"`
	Symbol     string    `json:"symbol,omitempty"`     // function name, type name, section heading
	SymbolType string    `json:"symbolType,omitempty"` // "func", "method", "type", "class", "section", "paragraph"
	Language   string    `json:"language,omitempty"`   // "go", "python", "markdown", etc.
	Score      float64   `json:"score,omitempty"`      // relevance score after query
	Source     string    `json:"source,omitempty"`     // "vector", "text", "keyword"
	Vector     []float32 `json:"vector,omitempty"`
}

type ChunkDiff struct {
	Op        byte // '+' added, '-' removed
	StartLine int
	EndLine   int
	Text      string
	Symbol    string
	SymbolType string
}

// ── RAGIndex ────────────────────────────────────────────────────────────────

type RAGIndex struct {
	cfg     RAGConfig
	db      *pgxpool.Pool
	http    *http.Client
	oai     *openai.Client
	stopMu  sync.Mutex
	stopped bool
}

func NewRAGIndex(ctx context.Context, cfg RAGConfig) (*RAGIndex, error) {
	cfg.applyDefaults()

	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("databaseURL is required for PostgreSQL RAG (set DATABASE_URL in .env)")
	}

	db, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	idx := &RAGIndex{
		cfg:  cfg,
		db:   db,
		http: &http.Client{Timeout: 30 * time.Second},
	}

	if cfg.OpenAIApiKey != "" {
		idx.oai = openai.NewClient(cfg.OpenAIApiKey)
	}

	if err := idx.initDB(ctx); err != nil {
		return nil, fmt.Errorf("failed to init database: %w", err)
	}

	return idx, nil
}

// ── schema management (idempotent migrations) ─────────────────────────────

func (r *RAGIndex) initDB(ctx context.Context) error {
	_, err := r.db.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS vector")
	if err != nil {
		return err
	}

	// Main table
	_, err = r.db.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS rag_chunks (
			id TEXT PRIMARY KEY,
			file_path TEXT NOT NULL,
			file_hash TEXT NOT NULL,
			start_line INT NOT NULL,
			end_line INT NOT NULL,
			text_content TEXT NOT NULL,
			embedding vector(1536)
		)
	`)
	if err != nil {
		return err
	}

	// ── Idempotent column additions ──
	migrations := []string{
		`ALTER TABLE rag_chunks ADD COLUMN IF NOT EXISTS symbol_name TEXT DEFAULT ''`,
		`ALTER TABLE rag_chunks ADD COLUMN IF NOT EXISTS symbol_type TEXT DEFAULT ''`,
		`ALTER TABLE rag_chunks ADD COLUMN IF NOT EXISTS language TEXT DEFAULT ''`,
		`ALTER TABLE rag_chunks ADD COLUMN IF NOT EXISTS file_summary TEXT DEFAULT ''`,
	}
	for _, m := range migrations {
		if _, e := r.db.Exec(ctx, m); e != nil {
			return fmt.Errorf("migration %q: %w", m[:60], e)
		}
	}

	// ── tsvector column for full-text search ──
	// Drop if it's a regular column from a previous incomplete migration,
	// then re-add as generated.
	_, err = r.db.Exec(ctx, `ALTER TABLE rag_chunks DROP COLUMN IF EXISTS text_tsv CASCADE`)
	if err != nil {
		return err
	}
	_, err = r.db.Exec(ctx, `
		ALTER TABLE rag_chunks ADD COLUMN text_tsv tsvector
		GENERATED ALWAYS AS (to_tsvector('english', coalesce(text_content,''))) STORED
	`)
	if err != nil {
		return err
	}

	// ── Indexes ──
	indexes := []string{
		`CREATE INDEX IF NOT EXISTS idx_rag_chunks_tsv ON rag_chunks USING GIN(text_tsv)`,
		`CREATE INDEX IF NOT EXISTS idx_rag_chunks_file_path ON rag_chunks(file_path)`,
		`CREATE INDEX IF NOT EXISTS idx_rag_chunks_language ON rag_chunks(language)`,
	}
	for _, idx := range indexes {
		if _, e := r.db.Exec(ctx, idx); e != nil {
			return fmt.Errorf("index %q: %w", idx[:60], e)
		}
	}

	// ── File summary table for multi-hop retrieval ──
	_, err = r.db.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS rag_file_summaries (
			file_path TEXT PRIMARY KEY,
			summary TEXT NOT NULL,
			language TEXT NOT NULL DEFAULT '',
			chunk_count INT NOT NULL DEFAULT 0,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`)
	if err != nil {
		return err
	}

	return nil
}

func (r *RAGIndex) Ping() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := r.db.Ping(ctx); err != nil {
		return fmt.Errorf("database ping failed: %w", err)
	}

	_, err := r.embed(ctx, "ping")
	return err
}

func (r *RAGIndex) Stats() string {
	var chunkCount, fileCount int
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	r.db.QueryRow(ctx, "SELECT count(*) FROM rag_chunks").Scan(&chunkCount)
	r.db.QueryRow(ctx, "SELECT count(DISTINCT file_path) FROM rag_chunks").Scan(&fileCount)

	return fmt.Sprintf("%d chunks from %d files", chunkCount, fileCount)
}

// ── language detection ────────────────────────────────────────────────────

func detectLanguage(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".go":
		return "go"
	case ".py":
		return "python"
	case ".md":
		return "markdown"
	case ".rs":
		return "rust"
	case ".java":
		return "java"
	case ".cpp", ".c", ".h", ".hpp":
		return "cpp"
	case ".ts", ".tsx":
		return "typescript"
	case ".js", ".jsx":
		return "javascript"
	case ".rb":
		return "ruby"
	case ".php":
		return "php"
	case ".cs":
		return "csharp"
	case ".swift":
		return "swift"
	case ".kt":
		return "kotlin"
	case ".sh", ".bash", ".zsh":
		return "shell"
	case ".json":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	case ".toml":
		return "toml"
	default:
		return "text"
	}
}

// ── semantic chunking ─────────────────────────────────────────────────────

// chunkBoundary describes one semantic unit within a file.
type chunkBoundary struct {
	startLine  int
	endLine    int // exclusive
	symbol     string
	symbolType string
}

func (r *RAGIndex) chunkFile(filePath, text string) []*Chunk {
	lang := detectLanguage(filePath)
	boundaries := findBoundaries(text, lang, r.cfg.ChunkLines, r.cfg.ChunkMinLines)
	if len(boundaries) == 0 {
		// Fallback: generic paragraph-based chunking
		boundaries = findGenericBoundaries(text, r.cfg.ChunkLines, r.cfg.ChunkMinLines, r.cfg.OverlapLines)
	}

	lines := strings.Split(text, "\n")
	var chunks []*Chunk
	for _, b := range boundaries {
		if b.startLine >= len(lines) {
			continue
		}
		end := b.endLine
		if end > len(lines) {
			end = len(lines)
		}
		if end <= b.startLine {
			continue
		}
		body := strings.Join(lines[b.startLine:end], "\n")
		if strings.TrimSpace(body) == "" {
			continue
		}
		h := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s", filePath, b.startLine, body)))
		chunks = append(chunks, &Chunk{
			ID:         fmt.Sprintf("%x", h)[:16],
			FilePath:   filePath,
			StartLine:  b.startLine + 1,
			EndLine:    end,
			Text:       body,
			Symbol:     b.symbol,
			SymbolType: b.symbolType,
			Language:   lang,
		})
	}
	return chunks
}

// findBoundaries detects semantic boundaries for known languages.
func findBoundaries(text, lang string, maxLines, minLines int) []chunkBoundary {
	switch lang {
	case "go":
		return findGoBoundaries(text, maxLines, minLines)
	case "python":
		return findPythonBoundaries(text, maxLines, minLines)
	case "markdown":
		return findMarkdownBoundaries(text, maxLines, minLines)
	case "json":
		return findJSONBoundaries(text, maxLines, minLines)
	default:
		return nil // use generic
	}
}

// ── Go chunking ───────────────────────────────────────────────────────────

var goFuncPattern = regexp.MustCompile(`^func\s+(\([^)]*\)\s+)?[A-Za-z_]\w*\s*\(`)
var goTypePattern = regexp.MustCompile(`^type\s+[A-Za-z_]\w*\s+`)
var goVarConstPattern = regexp.MustCompile(`^(var|const)\s+[A-Za-z_]\w*\s`)
var goBlockStart = regexp.MustCompile(`^(var|const)\s*\(`)

func findGoBoundaries(text string, maxLines, minLines int) []chunkBoundary {
	lines := strings.Split(text, "\n")
	var boundaries []chunkBoundary
	var current chunkBoundary
	depth := 0
	inBlock := false

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, "\t "))

		if !inBlock && depth == 0 {
			var sym, symType string

			switch {
			case goBlockStart.MatchString(trimmed):
				inBlock = true
				if current.startLine < i {
					boundaries = append(boundaries, current)
				}
				current = chunkBoundary{startLine: i, symbol: trimmed, symbolType: "block"}
				continue
			case goFuncPattern.MatchString(trimmed):
				sym = extractGoSymbol(trimmed)
				symType = "func"
			case goTypePattern.MatchString(trimmed):
				parts := strings.Fields(trimmed)
				if len(parts) >= 2 {
					sym = parts[1]
				}
				symType = "type"
			case goVarConstPattern.MatchString(trimmed):
				parts := strings.Fields(trimmed)
				if len(parts) >= 2 {
					sym = parts[1]
				}
				symType = parts[0] // "var" or "const"
			}

			if sym != "" {
				if current.startLine < i {
					boundaries = append(boundaries, current)
				}
				current = chunkBoundary{startLine: i, symbol: sym, symbolType: symType}
				continue
			}
		}

		// Track brace depth for top-level declarations
		if !inBlock {
			for _, ch := range trimmed {
				switch ch {
				case '{':
					depth++
				case '}':
					depth--
				}
			}
		}

		// Check for end of block (var/const block)
		if inBlock && trimmed == ")" {
			inBlock = false
			if i+1 > current.startLine+minLines {
				current.endLine = i + 1
				boundaries = append(boundaries, current)
			}
			current = chunkBoundary{startLine: i + 1}
		}

		// Check for closing brace at indent 0 (end of top-level declaration)
		if !inBlock && trimmed == "}" && depth >= 0 && indent == 0 {
			current.endLine = i + 1
			if current.endLine-current.startLine >= minLines {
				boundaries = append(boundaries, current)
			} else {
				// Merge small chunks with the previous one by extending it
				if len(boundaries) > 0 {
					boundaries[len(boundaries)-1].endLine = i + 1
				}
			}
			// Reset brace depth after closing
			depth = 0
			current = chunkBoundary{startLine: i + 1}
		}

		// Safety: if a single declaration is way over maxLines, force split
		if !inBlock && depth == 0 && current.startLine > 0 &&
			i-current.startLine >= maxLines && trimmed != "" && indent == 0 {
			current.endLine = i
			boundaries = append(boundaries, current)
			current = chunkBoundary{startLine: i}
		}
	}

	// Finalize last boundary
	if current.startLine < len(lines) {
		current.endLine = len(lines)
		if current.endLine-current.startLine >= minLines || len(boundaries) == 0 {
			boundaries = append(boundaries, current)
		} else if len(boundaries) > 0 {
			boundaries[len(boundaries)-1].endLine = len(lines)
		}
	}

	return boundaries
}

func extractGoSymbol(line string) string {
	// Handle methods: func (r *Type) MethodName(...
	if strings.HasPrefix(line, "func (") {
		idx := strings.Index(line, ")")
		if idx > 0 {
			rest := strings.TrimSpace(line[idx+1:])
			parts := strings.Fields(rest)
			if len(parts) > 0 {
				return parts[0] + " (method)"
			}
		}
	}
	// Handle functions: func MethodName(...
	parts := strings.Fields(line)
	if len(parts) >= 2 {
		return strings.Split(parts[1], "(")[0]
	}
	return ""
}

// ── Python chunking ───────────────────────────────────────────────────────

var pythonDefPattern = regexp.MustCompile(`^(async\s+)?def\s+[A-Za-z_]\w*\s*\(`)
var pythonClassPattern = regexp.MustCompile(`^class\s+[A-Za-z_]\w*\s*`)

func findPythonBoundaries(text string, maxLines, minLines int) []chunkBoundary {
	lines := strings.Split(text, "\n")
	var boundaries []chunkBoundary
	var current chunkBoundary
	indentStack := []int{}

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))

		isTopLevel := indent == 0

		var sym, symType string

		if isTopLevel {
			switch {
			case pythonClassPattern.MatchString(trimmed):
				parts := strings.Fields(trimmed)
				if len(parts) >= 2 {
					sym = strings.TrimRight(parts[1], ":")
				}
				symType = "class"
			case pythonDefPattern.MatchString(trimmed):
				parts := strings.Fields(trimmed)
				for _, p := range parts {
					if p == "def" || p == "async" {
						continue
					}
					sym = strings.Split(p, "(")[0]
					break
				}
				symType = "func"
			}
		}

		if sym != "" {
			if current.startLine < i {
				boundaries = append(boundaries, current)
			}
			current = chunkBoundary{startLine: i, symbol: sym, symbolType: symType}
			indentStack = append(indentStack, indent)
		}

		// Detect end of current definition by dedent
		if len(indentStack) > 0 && indent <= indentStack[len(indentStack)-1] && i > current.startLine {
			if strings.TrimSpace(lines[i-1]) != "" && !isContinuationLine(strings.TrimSpace(lines[i-1])) {
				current.endLine = i
				if current.endLine-current.startLine >= minLines {
					boundaries = append(boundaries, current)
				} else if len(boundaries) > 0 {
					boundaries[len(boundaries)-1].endLine = i
				}
				indentStack = indentStack[:len(indentStack)-1]
				current = chunkBoundary{startLine: i}
			}
		}

		// Safety max lines split
		if current.startLine > 0 && i-current.startLine >= maxLines {
			current.endLine = i
			if current.endLine-current.startLine >= minLines {
				boundaries = append(boundaries, current)
			} else if len(boundaries) > 0 {
				boundaries[len(boundaries)-1].endLine = i
			}
			current = chunkBoundary{startLine: i}
		}
	}

	if current.startLine < len(lines) {
		current.endLine = len(lines)
		if current.endLine-current.startLine >= minLines || len(boundaries) == 0 {
			boundaries = append(boundaries, current)
		} else if len(boundaries) > 0 {
			boundaries[len(boundaries)-1].endLine = len(lines)
		}
	}

	return boundaries
}

func isContinuationLine(s string) bool {
	return strings.HasSuffix(s, "\\") || strings.HasSuffix(strings.TrimSpace(s), ":")
}

// ── Markdown chunking ─────────────────────────────────────────────────────

var mdHeading = regexp.MustCompile(`^#{1,4}\s+\S`)

func findMarkdownBoundaries(text string, maxLines, minLines int) []chunkBoundary {
	lines := strings.Split(text, "\n")
	var boundaries []chunkBoundary
	var current chunkBoundary

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if mdHeading.MatchString(trimmed) {
			if current.startLine < i && i-current.startLine >= minLines {
				boundaries = append(boundaries, current)
			} else if len(boundaries) > 0 && current.startLine < i {
				boundaries[len(boundaries)-1].endLine = i
			}
			current = chunkBoundary{startLine: i, symbol: trimmed, symbolType: "section"}
			continue
		}

		// Force split on very long sections
		if current.startLine > 0 && i-current.startLine >= maxLines {
			current.endLine = i
			if current.endLine-current.startLine >= minLines {
				boundaries = append(boundaries, current)
			} else if len(boundaries) > 0 {
				boundaries[len(boundaries)-1].endLine = i
			}
			current = chunkBoundary{startLine: i}
		}
	}

	if current.startLine < len(lines) {
		current.endLine = len(lines)
		if current.endLine-current.startLine >= minLines || len(boundaries) == 0 {
			boundaries = append(boundaries, current)
		} else if len(boundaries) > 0 {
			boundaries[len(boundaries)-1].endLine = len(lines)
		}
	}

	return boundaries
}

// ── JSON chunking ─────────────────────────────────────────────────────────

func findJSONBoundaries(text string, maxLines, minLines int) []chunkBoundary {
	// For JSON, treat top-level keys or large arrays as boundaries.
	lines := strings.Split(text, "\n")
	var boundaries []chunkBoundary
	var current chunkBoundary
	bracketDepth := 0
	inKey := false

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		for _, ch := range trimmed {
			switch ch {
			case '{':
				bracketDepth++
				if bracketDepth == 2 && !inKey {
					// Top-level key boundary
					if current.startLine < i && i-current.startLine >= minLines {
						boundaries = append(boundaries, current)
					}
					current = chunkBoundary{startLine: i, symbol: "", symbolType: "object"}
				}
			case '}':
				bracketDepth--
				if bracketDepth == 1 {
					current.endLine = i + 1
					if current.endLine-current.startLine >= minLines {
						boundaries = append(boundaries, current)
					}
					current = chunkBoundary{startLine: i + 1}
				}
			}
		}

		// Track if we're in a key
		inKey = strings.Contains(trimmed, ":") && !strings.HasPrefix(trimmed, "}")
	}

	// Split overlarge sections
	if bracketDepth <= 1 && current.startLine > 0 {
		var refined []chunkBoundary
		for _, b := range boundaries {
			if b.endLine-b.startLine > maxLines {
				sub := splitGenericSection(lines, b.startLine, b.endLine, maxLines, minLines)
				for _, s := range sub {
					s.symbol = b.symbol
					s.symbolType = b.symbolType
					refined = append(refined, s)
				}
			} else {
				refined = append(refined, b)
			}
		}
		return refined
	}

	if current.startLine < len(lines) {
		current.endLine = len(lines)
		if current.endLine-current.startLine >= minLines || len(boundaries) == 0 {
			boundaries = append(boundaries, current)
		} else if len(boundaries) > 0 {
			boundaries[len(boundaries)-1].endLine = len(lines)
		}
	}

	return boundaries
}

// ── Generic chunking (paragraph-based with overlap) ──────────────────────

func findGenericBoundaries(text string, maxLines, minLines, overlap int) []chunkBoundary {
	lines := strings.Split(text, "\n")

	// First, try paragraph breaks (double newlines)
	var boundaries []chunkBoundary
	start := 0
	inParagraph := false

	for i := 0; i <= len(lines); i++ {
		isBlank := i == len(lines) || strings.TrimSpace(lines[i]) == ""

		if !isBlank && !inParagraph {
			start = i
			inParagraph = true
		} else if isBlank && inParagraph {
			// End of paragraph
			end := i
			if end-start >= minLines || len(boundaries) == 0 {
				boundaries = append(boundaries, chunkBoundary{
					startLine:  start,
					endLine:    end,
					symbol:     "",
					symbolType: "paragraph",
				})
			} else if len(boundaries) > 0 {
				// Merge small paragraph with previous
				boundaries[len(boundaries)-1].endLine = end
			}
			inParagraph = false
		}
	}

	// Handle last paragraph
	if inParagraph {
		end := len(lines)
		if end-start >= minLines || len(boundaries) == 0 {
			boundaries = append(boundaries, chunkBoundary{
				startLine:  start,
				endLine:    end,
				symbol:     "",
				symbolType: "paragraph",
			})
		} else if len(boundaries) > 0 {
			boundaries[len(boundaries)-1].endLine = end
		}
	}

	// If paragraphs still too large, split with overlap
	if len(boundaries) == 1 && boundaries[0].endLine-boundaries[0].startLine > maxLines {
		return splitGenericSection(lines, 0, len(lines), maxLines, minLines)
	}

	return boundaries
}

func splitGenericSection(lines []string, start, end, maxLines, minLines int) []chunkBoundary {
	step := maxLines - minLines
	if step <= 0 {
		step = maxLines / 2
	}
	var boundaries []chunkBoundary
	for s := start; s < end; s += step {
		e := s + maxLines
		if e > end {
			e = end
		}
		if e-s >= minLines {
			boundaries = append(boundaries, chunkBoundary{
				startLine:  s,
				endLine:    e,
				symbol:     "",
				symbolType: "paragraph",
			})
		}
		if e >= end {
			break
		}
	}
	return boundaries
}

// ── file summary generation ───────────────────────────────────────────────

func (r *RAGIndex) buildFileSummary(filePath, text string) string {
	lines := strings.Split(text, "\n")
	nonEmpty := 0
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			nonEmpty++
		}
	}
	lang := detectLanguage(filePath)
	ext := filepath.Ext(filePath)

	// Extract first meaningful comment/heading/docstring
	var firstLine string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		// Skip shebang
		if strings.HasPrefix(t, "#!") {
			continue
		}
		firstLine = t
		break
	}

	// Count declarations
	funcCount := 0
	typeCount := 0
	for _, l := range lines {
		t := strings.TrimSpace(l)
		switch lang {
		case "go":
			if strings.HasPrefix(t, "func ") || strings.HasPrefix(t, "func (") {
				funcCount++
			} else if strings.HasPrefix(t, "type ") {
				typeCount++
			}
		case "python":
			if strings.HasPrefix(t, "def ") || strings.HasPrefix(t, "async def ") {
				funcCount++
			} else if strings.HasPrefix(t, "class ") {
				typeCount++
			}
		case "markdown":
			if strings.HasPrefix(t, "# ") || strings.HasPrefix(t, "## ") {
				funcCount++
			}
		}
	}

	summary := fmt.Sprintf("%s file — %d lines, %d non-empty", ext, len(lines), nonEmpty)
	if funcCount > 0 {
		summary += fmt.Sprintf(", %d declarations/sections", funcCount)
	}
	if typeCount > 0 {
		summary += fmt.Sprintf(", %d types", typeCount)
	}
	if firstLine != "" {
		// Truncate first line if too long
		firstRunes := []rune(firstLine)
		if len(firstRunes) > 80 {
			firstLine = string(firstRunes[:77]) + "..."
		}
		summary += ". First: " + firstLine
	}

	return summary
}

// ── indexing ───────────────────────────────────────────────────────────────

// IndexDirectory indexes only changed chunks, leaving untouched chunks in place.
func (r *RAGIndex) IndexDirectory(ctx context.Context, dir string, progress func(file string, done, total, added, removed int, diffs []ChunkDiff)) (int, int, error) {
	extSet := make(map[string]bool, len(r.cfg.Extensions))
	for _, e := range r.cfg.Extensions {
		extSet[e] = true
	}

	var files []string
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", ".rag", "dist", "build", "__pycache__",
				"memory", "wallpapers":
				return filepath.SkipDir
			}
			return nil
		}
		// Skip runtime/noise files that change every session.
		name := d.Name()
		if name == "kanban_tasks.json" || strings.HasSuffix(name, ".log") {
			return nil
		}
		if extSet[filepath.Ext(path)] {
			files = append(files, path)
		}
		return nil
	})

	rows, err := r.db.Query(ctx, "SELECT DISTINCT file_path, file_hash FROM rag_chunks")
	dbHashes := make(map[string]string)
	if err == nil {
		for rows.Next() {
			var p, h string
			if rows.Scan(&p, &h) == nil {
				dbHashes[p] = h
			}
		}
		rows.Close()
	}

	currentHashes := make(map[string]string, len(files))
	for _, f := range files {
		if h, err := fileContentHash(f); err == nil {
			currentHashes[f] = h
		}
	}

	// Delete chunks for files no longer on disk.
	for f := range dbHashes {
		if _, exists := currentHashes[f]; !exists {
			_, _ = r.db.Exec(ctx, "DELETE FROM rag_chunks WHERE file_path = $1", f)
			_, _ = r.db.Exec(ctx, "DELETE FROM rag_file_summaries WHERE file_path = $1", f)
		}
	}

	// Collect files whose content changed.
	var toIndex []string
	for _, f := range files {
		if dbHashes[f] != currentHashes[f] {
			toIndex = append(toIndex, f)
		}
	}

	var totalAdded, totalRemoved int
	for i, f := range toIndex {
		select {
		case <-ctx.Done():
			return totalAdded, totalRemoved, ctx.Err()
		default:
		}
		added, removed, diffs, err := r.indexFile(ctx, f, currentHashes[f])
		totalAdded += added
		totalRemoved += removed
		if progress != nil {
			progress(f, i+1, len(toIndex), added, removed, diffs)
		}
		if err != nil {
			return totalAdded, totalRemoved, err
		}
	}

	return totalAdded, totalRemoved, nil
}

type storedChunk struct {
	id         string
	startLine  int
	endLine    int
	text       string
	symbol     string
	symbolType string
}

func (r *RAGIndex) indexFile(ctx context.Context, path string, fileHash string) (added, removed int, diffs []ChunkDiff, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, nil, err
	}
	if !looksLikeText(data) {
		return 0, 0, nil, nil
	}

	text := string(data)
	newChunks := r.chunkFile(path, text)

	newIDs := make(map[string]bool, len(newChunks))
	for _, c := range newChunks {
		newIDs[c.ID] = true
	}

	// Load existing chunks from DB
	rows, qErr := r.db.Query(ctx,
		"SELECT id, start_line, end_line, text_content, symbol_name, symbol_type FROM rag_chunks WHERE file_path = $1", path)
	existing := make(map[string]storedChunk)
	if qErr == nil {
		for rows.Next() {
			var sc storedChunk
			if rows.Scan(&sc.id, &sc.startLine, &sc.endLine, &sc.text, &sc.symbol, &sc.symbolType) == nil {
				existing[sc.id] = sc
			}
		}
		rows.Close()
	}

	// Delete stale chunks
	for id, sc := range existing {
		if !newIDs[id] {
			if _, delErr := r.db.Exec(ctx, "DELETE FROM rag_chunks WHERE id = $1", id); delErr == nil {
				removed++
				diffs = append(diffs, ChunkDiff{Op: '-', StartLine: sc.startLine, EndLine: sc.endLine, Text: sc.text, Symbol: sc.symbol, SymbolType: sc.symbolType})
			}
		}
	}

	// Embed and insert new chunks
	for _, c := range newChunks {
		if _, ok := existing[c.ID]; ok {
			continue
		}
		vec, embErr := r.embed(ctx, c.Text)
		if embErr != nil {
			return added, removed, diffs, embErr
		}
		_, insErr := r.db.Exec(ctx, `
			INSERT INTO rag_chunks (id, file_path, file_hash, start_line, end_line, text_content, embedding, symbol_name, symbol_type, language)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (id) DO NOTHING
		`, c.ID, path, fileHash, c.StartLine, c.EndLine, c.Text, pgvector.NewVector(vec), c.Symbol, c.SymbolType, c.Language)
		if insErr != nil {
			return added, removed, diffs, insErr
		}
		added++
		diffs = append(diffs, ChunkDiff{Op: '+', StartLine: c.StartLine, EndLine: c.EndLine, Text: c.Text, Symbol: c.Symbol, SymbolType: c.SymbolType})
	}

	// Update file summary
	summary := r.buildFileSummary(path, text)
	_, _ = r.db.Exec(ctx, `
		INSERT INTO rag_file_summaries (file_path, summary, language, chunk_count, updated_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (file_path) DO UPDATE SET
			summary = EXCLUDED.summary,
			language = EXCLUDED.language,
			chunk_count = EXCLUDED.chunk_count,
			updated_at = NOW()
	`, path, summary, detectLanguage(path), len(newChunks))

	sort.Slice(diffs, func(i, j int) bool { return diffs[i].StartLine < diffs[j].StartLine })

	return added, removed, diffs, nil
}

// ── query expansion ───────────────────────────────────────────────────────

// expandQuery generates search variants from the user's query.
func expandQuery(query string) []string {
	variants := []string{query}

	// Only expand if enabled and query is long enough
	if len(query) < 5 {
		return variants
	}

	// Variant 1: Keyword-extracted (remove common stopwords, keep significant terms)
	keywords := extractKeywords(query)
	if len(keywords) > 0 {
		kwQuery := strings.Join(keywords, " ")
		if kwQuery != query && len(kwQuery) > 3 {
			variants = append(variants, kwQuery)
		}
	}

	// Variant 2: Concise noun/verb focused
	concise := extractSignificant(query)
	if concise != "" && concise != query && concise != strings.Join(keywords, " ") {
		variants = append(variants, concise)
	}

	return variants
}

var stopwords = map[string]bool{
	"a": true, "an": true, "the": true, "is": true, "are": true, "was": true,
	"were": true, "be": true, "been": true, "being": true, "have": true,
	"has": true, "had": true, "do": true, "does": true, "did": true,
	"will": true, "would": true, "could": true, "should": true, "may": true,
	"might": true, "shall": true, "can": true, "to": true, "of": true,
	"in": true, "for": true, "on": true, "with": true, "at": true,
	"by": true, "from": true, "as": true, "into": true, "through": true,
	"during": true, "before": true, "after": true, "above": true,
	"below": true, "between": true, "out": true, "off": true, "over": true,
	"under": true, "again": true, "further": true, "then": true, "once": true,
	"here": true, "there": true, "when": true, "where": true, "why": true,
	"how": true, "all": true, "each": true, "every": true, "both": true,
	"few": true, "more": true, "most": true, "other": true, "some": true,
	"such": true, "no": true, "nor": true, "not": true, "only": true,
	"own": true, "same": true, "so": true, "than": true, "too": true,
	"very": true, "just": true, "because": true, "but": true, "and": true,
	"or": true, "if": true, "while": true, "about": true, "up": true,
	"this": true, "that": true, "these": true, "those": true, "it": true,
	"its": true, "what": true, "which": true, "who": true, "whom": true,
	"i": true, "me": true, "my": true, "we": true, "you": true, "your": true,
	"please": true, "doing": true,
}

func extractKeywords(query string) []string {
	fields := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.'
	})
	var keywords []string
	seen := make(map[string]bool)
	for _, f := range fields {
		f = strings.Trim(f, "._-")
		if f == "" || stopwords[f] || len(f) < 2 {
			continue
		}
		if seen[f] {
			continue
		}
		seen[f] = true
		keywords = append(keywords, f)
	}
	return keywords
}

func extractSignificant(query string) string {
	// Prioritize likely code-related terms: camelCase, PascalCase, snake_case, dot.separated
	fields := strings.Fields(query)
	var significant []string
	for _, f := range fields {
		clean := strings.Trim(f, ".,;:!?()[]{}\"'")
		if clean == "" {
			continue
		}
		// Keep terms that look like identifiers
		if strings.Contains(clean, "_") || strings.Contains(clean, ".") ||
			strings.Contains(clean, "/") || strings.Contains(clean, "-") {
			significant = append(significant, clean)
		} else if len(clean) > 3 && !stopwords[strings.ToLower(clean)] {
			// Check if it looks like PascalCase or camelCase
			hasUpper := false
			for _, r := range clean {
				if unicode.IsUpper(r) {
					hasUpper = true
					break
				}
			}
			if hasUpper {
				significant = append(significant, clean)
			}
		}
	}

	// Also include file extensions mentioned
	if strings.Contains(query, ".go") || strings.Contains(query, ".py") ||
		strings.Contains(query, ".ts") || strings.Contains(query, ".js") {
		significant = append(significant, "file", "code")
	}

	return strings.Join(significant, " ")
}

// ── multi-hop retrieval ───────────────────────────────────────────────────

func (r *RAGIndex) multiHopRetrieve(ctx context.Context, query string, topK int) ([]*Chunk, error) {
	if topK <= 0 {
		topK = r.cfg.TopK
	}

	// Step 1: Find relevant files via file summaries (fast text search)
	relevantFiles, err := r.findRelevantFiles(ctx, query)
	if err != nil {
		// Fall through to direct vector search
		return r.hybridSearch(ctx, query, topK)
	}

	if len(relevantFiles) == 0 {
		return r.hybridSearch(ctx, query, topK)
	}

	// Step 2: Deep search only within relevant files
	fileList := make([]string, 0, len(relevantFiles))
	for f := range relevantFiles {
		fileList = append(fileList, f)
	}

	// Limit to top 5 most relevant files
	if len(fileList) > 5 {
		fileList = fileList[:5]
	}

	// Do hybrid search scoped to these files + a broader search as fallback
	scopedChunks, err := r.hybridSearchScoped(ctx, query, topK*2, fileList)
	if err != nil {
		return r.hybridSearch(ctx, query, topK)
	}

	// If scoped search found enough results, return them
	if len(scopedChunks) >= topK {
		return scopedChunks[:min2(topK, len(scopedChunks))], nil
	}

	// Otherwise, also do a broad search and merge
	broadChunks, err := r.hybridSearch(ctx, query, topK)
	if err != nil {
		return scopedChunks, nil
	}

	// Merge: scoped results first, then broad results for remaining slots
	seen := make(map[string]bool, len(scopedChunks)+len(broadChunks))
	merged := make([]*Chunk, 0, topK)
	for _, c := range scopedChunks {
		if !seen[c.ID] {
			seen[c.ID] = true
			merged = append(merged, c)
		}
	}
	for _, c := range broadChunks {
		if len(merged) >= topK {
			break
		}
		if !seen[c.ID] {
			seen[c.ID] = true
			merged = append(merged, c)
		}
	}
	return merged, nil
}

func (r *RAGIndex) findRelevantFiles(ctx context.Context, query string) (map[string]float64, error) {
	keywords := extractKeywords(query)
	if len(keywords) == 0 {
		return nil, nil
	}

	// Build tsquery from keywords
	var tsqueryParts []string
	for _, kw := range keywords {
		tsqueryParts = append(tsqueryParts, kw+":*")
	}
	if len(tsqueryParts) == 0 {
		return nil, nil
	}
	tsquery := strings.Join(tsqueryParts, " & ")

	rows, err := r.db.Query(ctx, `
		SELECT file_path, 
			ts_rank(to_tsvector('english', summary), to_tsquery('english', $1)) AS rank,
			chunk_count
		FROM rag_file_summaries
		WHERE to_tsvector('english', summary) @@ to_tsquery('english', $1)
		ORDER BY rank DESC, chunk_count DESC
		LIMIT 10
	`, tsquery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[string]float64)
	for rows.Next() {
		var path string
		var rank float64
		var count int
		if rows.Scan(&path, &rank, &count) == nil && rank > 0 {
			result[path] = rank
		}
	}
	return result, nil
}

// ── hybrid search (vector + text) ─────────────────────────────────────────

func (r *RAGIndex) hybridSearch(ctx context.Context, query string, topK int) ([]*Chunk, error) {
	if topK <= 0 {
		topK = r.cfg.TopK
	}

	qVec, err := r.embed(ctx, query)
	if err != nil {
		return nil, err
	}

	keywords := extractKeywords(query)

	// Build tsquery from keywords
	var tsquery string
	if len(keywords) > 0 {
		var parts []string
		for _, kw := range keywords {
			parts = append(parts, kw+":*")
		}
		tsquery = strings.Join(parts, " & ")
	}

	searchK := topK * 3 // Retrieve extra candidates for reranking

	// Declare rows outside the if block so it's accessible afterward
	if tsquery == "" {
		return r.vectorSearch(ctx, qVec, topK)
	}

	rows, err := r.db.Query(ctx, `
		SELECT id, file_path, start_line, end_line, text_content,
			symbol_name, symbol_type, language,
			(1 - (embedding <=> $1)) AS vec_score,
			COALESCE(ts_rank(text_tsv, to_tsquery('english', $2)), 0) AS txt_score
		FROM rag_chunks
		WHERE embedding IS NOT NULL
		ORDER BY 
			((1 - (embedding <=> $1)) * $3 + 
			 COALESCE(ts_rank(text_tsv, to_tsquery('english', $2)), 0) * $4) DESC
		LIMIT $5
	`, pgvector.NewVector(qVec), tsquery, r.cfg.VectorWeight, r.cfg.TextWeight, searchK)
	if err != nil {
		// Fall back to vector-only
		return r.vectorSearch(ctx, qVec, topK)
	}
	defer rows.Close()

	var chunks []*Chunk
	for rows.Next() {
		var c Chunk
		var vecScore, txtScore float64
		if err := rows.Scan(&c.ID, &c.FilePath, &c.StartLine, &c.EndLine,
			&c.Text, &c.Symbol, &c.SymbolType, &c.Language,
			&vecScore, &txtScore); err != nil {
			continue
		}
		c.Score = vecScore*r.cfg.VectorWeight + txtScore*r.cfg.TextWeight
		chunks = append(chunks, &c)
	}

	if len(chunks) == 0 {
		return r.vectorSearch(ctx, qVec, topK)
	}

	return r.rerankAndFilter(chunks, query, topK)
}

func (r *RAGIndex) vectorSearch(ctx context.Context, qVec []float32, topK int) ([]*Chunk, error) {
	searchK := topK * 3
	rows, err := r.db.Query(ctx, `
		SELECT id, file_path, start_line, end_line, text_content,
			symbol_name, symbol_type, language,
			(1 - (embedding <=> $1)) AS score
		FROM rag_chunks
		WHERE embedding IS NOT NULL
		ORDER BY embedding <=> $1
		LIMIT $2
	`, pgvector.NewVector(qVec), searchK)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var chunks []*Chunk
	for rows.Next() {
		var c Chunk
		if err := rows.Scan(&c.ID, &c.FilePath, &c.StartLine, &c.EndLine,
			&c.Text, &c.Symbol, &c.SymbolType, &c.Language, &c.Score); err != nil {
			continue
		}
		chunks = append(chunks, &c)
	}
	return chunks, nil
}

func (r *RAGIndex) hybridSearchScoped(ctx context.Context, query string, topK int, filePaths []string) ([]*Chunk, error) {
	if len(filePaths) == 0 {
		return r.hybridSearch(ctx, query, topK)
	}

	qVec, err := r.embed(ctx, query)
	if err != nil {
		return nil, err
	}

	keywords := extractKeywords(query)
	var tsquery string
	if len(keywords) > 0 {
		var parts []string
		for _, kw := range keywords {
			parts = append(parts, kw+":*")
		}
		tsquery = strings.Join(parts, " & ")
	}

	searchK := topK * 2

	if tsquery != "" {
		rows, err := r.db.Query(ctx, `
			SELECT id, file_path, start_line, end_line, text_content,
				symbol_name, symbol_type, language,
				(1 - (embedding <=> $1)) AS vec_score,
				COALESCE(ts_rank(text_tsv, to_tsquery('english', $2)), 0) AS txt_score
			FROM rag_chunks
			WHERE embedding IS NOT NULL AND file_path = ANY($3)
			ORDER BY 
				((1 - (embedding <=> $1)) * $4 + 
				 COALESCE(ts_rank(text_tsv, to_tsquery('english', $2)), 0) * $5) DESC
			LIMIT $6
		`, pgvector.NewVector(qVec), tsquery, filePaths, r.cfg.VectorWeight, r.cfg.TextWeight, searchK)
		if err != nil {
			goto fallback
		}
		defer rows.Close()

		var chunks []*Chunk
		for rows.Next() {
			var c Chunk
			var vecScore, txtScore float64
			if err := rows.Scan(&c.ID, &c.FilePath, &c.StartLine, &c.EndLine,
				&c.Text, &c.Symbol, &c.SymbolType, &c.Language,
				&vecScore, &txtScore); err != nil {
				continue
			}
			c.Score = vecScore*r.cfg.VectorWeight + txtScore*r.cfg.TextWeight
			chunks = append(chunks, &c)
		}
		if len(chunks) > 0 {
			return r.rerankAndFilter(chunks, query, min2(topK, len(chunks)))
		}
	}

fallback:
	rows, err := r.db.Query(ctx, `
		SELECT id, file_path, start_line, end_line, text_content,
			symbol_name, symbol_type, language,
			(1 - (embedding <=> $1)) AS score
		FROM rag_chunks
		WHERE embedding IS NOT NULL AND file_path = ANY($2)
		ORDER BY embedding <=> $1
		LIMIT $3
	`, pgvector.NewVector(qVec), filePaths, searchK)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var chunks []*Chunk
	for rows.Next() {
		var c Chunk
		if err := rows.Scan(&c.ID, &c.FilePath, &c.StartLine, &c.EndLine,
			&c.Text, &c.Symbol, &c.SymbolType, &c.Language, &c.Score); err != nil {
			continue
		}
		chunks = append(chunks, &c)
	}
	return chunks, nil
}

// ── reranking ─────────────────────────────────────────────────────────────

func (r *RAGIndex) rerankAndFilter(chunks []*Chunk, query string, topK int) ([]*Chunk, error) {
	if len(chunks) <= topK {
		// Still compute keyword scores for ordering
		for _, c := range chunks {
			c.Score += keywordOverlap(query, c.Text) * r.cfg.KeywordWeight
		}
		sort.Slice(chunks, func(i, j int) bool {
			return chunks[i].Score > chunks[j].Score
		})
		return chunks, nil
	}

	// Compute keyword overlap score and add to existing score
	queryKeywords := extractKeywords(query)

	for _, c := range chunks {
		overlap := keywordOverlapScores(queryKeywords, c.Text)
		c.Score += overlap * r.cfg.KeywordWeight
		c.Source = "hybrid"
	}

	// Sort by combined score descending
	sort.Slice(chunks, func(i, j int) bool {
		if chunks[i].Score == chunks[j].Score {
			// Tie-break: prefer chunks with symbol metadata
			if chunks[i].Symbol != chunks[j].Symbol {
				return chunks[i].Symbol != ""
			}
			// Prefer shorter chunks (more focused)
			return (chunks[i].EndLine - chunks[i].StartLine) < (chunks[j].EndLine - chunks[j].StartLine)
		}
		return chunks[i].Score > chunks[j].Score
	})

	// Deduplicate: if two chunks have the same file+start_line, keep the higher scored one
	seen := make(map[string]bool, len(chunks))
	deduped := make([]*Chunk, 0, len(chunks))
	for _, c := range chunks {
		key := c.FilePath + ":" + c.Symbol + ":" + c.SymbolType
		if c.Symbol == "" {
			key = c.FilePath + ":" + itoa(c.StartLine)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		deduped = append(deduped, c)
	}

	// Return topK
	if len(deduped) > topK {
		deduped = deduped[:topK]
	}
	return deduped, nil
}

func keywordOverlapScores(keywords []string, text string) float64 {
	if len(keywords) == 0 {
		return 0
	}
	textLower := strings.ToLower(text)
	matched := 0
	for _, kw := range keywords {
		if strings.Contains(textLower, kw) {
			matched++
		}
	}
	return float64(matched) / float64(len(keywords))
}

func keywordOverlap(query, _ string) float64 {
	// Deprecated: use keywordOverlapScores instead
	kw := extractKeywords(query)
	if len(kw) == 0 {
		return 0
	}
	return float64(len(kw)) * 0.01 // placeholder
}

func min2(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func itoa(i int) string {
	return fmt.Sprintf("%d", i)
}

// ── public Query (used by agent) ──────────────────────────────────────────

func (r *RAGIndex) Query(ctx context.Context, query string, topK int) ([]*Chunk, error) {
	if topK <= 0 {
		topK = r.cfg.FinalK
	}

	// Option 1: Multi-hop retrieval (if file summaries exist)
	// Check if file summary table has entries
	var summaryCount int
	r.db.QueryRow(ctx, "SELECT count(*) FROM rag_file_summaries").Scan(&summaryCount)
	if summaryCount > 0 {
		chunks, err := r.multiHopRetrieve(ctx, query, topK)
		if err == nil && len(chunks) > 0 {
			return r.truncateChunks(chunks, r.cfg.MaxContextTokens), nil
		}
	}

	// Option 2: Query expansion (multiple embeddings merged)
	if r.cfg.QueryExpansion {
		variants := expandQuery(query)
		if len(variants) > 1 {
			return r.expandedQuery(ctx, variants, topK)
		}
	}

	// Option 3: Standard hybrid search
	chunks, err := r.hybridSearch(ctx, query, topK)
	if err != nil {
		return nil, err
	}

	return r.truncateChunks(chunks, r.cfg.MaxContextTokens), nil
}

// expandedQuery runs multiple search variants and merges results.
func (r *RAGIndex) expandedQuery(ctx context.Context, variants []string, topK int) ([]*Chunk, error) {
	type result struct {
		chunks []*Chunk
		err    error
	}

	// Search each variant
	allChunks := make([]*Chunk, 0, topK*3)
	seen := make(map[string]bool)

	for _, v := range variants {
		chunks, err := r.hybridSearch(ctx, v, topK*2)
		if err != nil {
			continue
		}
		for _, c := range chunks {
			if !seen[c.ID] {
				// Boost score for appearing across multiple query variants
				seen[c.ID] = true
				c.Score *= 1.1 // Slight boost for multi-variant matches
				allChunks = append(allChunks, c)
			} else {
				// Already seen — boost its score
				c.Score *= 1.2
			}
		}
	}

	// Re-sort by score
	sort.Slice(allChunks, func(i, j int) bool {
		return allChunks[i].Score > allChunks[j].Score
	})

	if len(allChunks) > topK {
		allChunks = allChunks[:topK]
	}

	return allChunks, nil
}

// ── context optimization ──────────────────────────────────────────────────

// truncateChunks limits total text content to maxTokens (rough estimate: 4 chars = 1 token).
func (r *RAGIndex) truncateChunks(chunks []*Chunk, maxTokens int) []*Chunk {
	if maxTokens <= 0 || len(chunks) == 0 {
		return chunks
	}

	// Already sorted by score descending from rerankAndFilter
	totalChars := 0
	budget := maxTokens * 4 // rough 4 chars per token

	var result []*Chunk
	for _, c := range chunks {
		chars := len(c.Text)
		if totalChars+chars > budget && len(result) > 0 {
			// If we can't fit the whole chunk, truncate its text
			remaining := budget - totalChars
			if remaining > 80 { // Only truncate if we can fit a meaningful amount
				c.Text = c.Text[:remaining] + "\n// … (truncated)"
				result = append(result, c)
			}
			break
		}
		totalChars += chars
		result = append(result, c)
	}
	return result
}

// ── FormatContext (used by agent for injection) ───────────────────────────

func FormatContext(chunks []*Chunk) string {
	if len(chunks) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("─── Retrieved codebase context (ranked by relevance) ───\n\n")

	for _, c := range chunks {
		// Rich header with metadata
		header := fmt.Sprintf("// %s  lines %d–%d", c.FilePath, c.StartLine, c.EndLine)
		if c.Symbol != "" {
			header += fmt.Sprintf("  [%s: %s]", c.SymbolType, c.Symbol)
		}
		if c.Language != "" {
			header += fmt.Sprintf("  [%s]", c.Language)
		}
		if c.Score > 0 {
			header += fmt.Sprintf("  (relevance: %.2f)", c.Score)
		}
		sb.WriteString(header)
		sb.WriteByte('\n')

		sb.WriteString(c.Text)
		if !strings.HasSuffix(c.Text, "\n") {
			sb.WriteByte('\n')
		}
		sb.WriteByte('\n')
	}
	sb.WriteString("─── End of context ───\n")
	return sb.String()
}

// FormatContextBrief returns a condensed context (for search_codebase tool)
func FormatContextBrief(chunks []*Chunk) string {
	if len(chunks) == 0 {
		return "No relevant results found."
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Found %d relevant chunks:\n\n", len(chunks)))
	for i, c := range chunks {
		sb.WriteString(fmt.Sprintf("[%d] %s  lines %d–%d", i+1, c.FilePath, c.StartLine, c.EndLine))
		if c.Symbol != "" {
			sb.WriteString(fmt.Sprintf("  [%s]", c.Symbol))
		}
		if c.Score > 0 {
			sb.WriteString(fmt.Sprintf("  score: %.3f", c.Score))
		}
		sb.WriteByte('\n')

		// Show first few lines as preview
		lines := strings.Split(c.Text, "\n")
		previewLines := 5
		if len(lines) < previewLines {
			previewLines = len(lines)
		}
		for _, l := range lines[:previewLines] {
			sb.WriteString("  " + l + "\n")
		}
		if len(lines) > previewLines {
			sb.WriteString(fmt.Sprintf("  … (%d more lines)\n", len(lines)-previewLines))
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func UniqueFiles(chunks []*Chunk) int {
	seen := make(map[string]bool, len(chunks))
	for _, c := range chunks {
		seen[c.FilePath] = true
	}
	return len(seen)
}

// ── embeddings ─────────────────────────────────────────────────────────────

func (r *RAGIndex) embed(ctx context.Context, text string) ([]float32, error) {
	if r.oai != nil {
		req := openai.EmbeddingRequest{
			Input: []string{text},
			Model: openai.SmallEmbedding3,
		}
		resp, err := r.oai.CreateEmbeddings(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("openai embedding: %w", err)
		}
		if len(resp.Data) == 0 {
			return nil, fmt.Errorf("empty embedding response from openai")
		}
		return resp.Data[0].Embedding, nil
	}

	body, _ := json.Marshal(map[string]interface{}{
		"model": r.cfg.EmbeddingModel,
		"input": text,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(r.cfg.EmbeddingURL, "/")+"/embeddings",
		bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := r.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embedding API unavailable: %w", err)
	}
	defer resp.Body.Close()

	var result struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode embedding: %w", err)
	}
	if result.Error != nil {
		return nil, fmt.Errorf("embedding error: %s", result.Error.Message)
	}
	if len(result.Data) == 0 || len(result.Data[0].Embedding) == 0 {
		return nil, fmt.Errorf("empty embedding response")
	}
	return result.Data[0].Embedding, nil
}

// ── helpers ────────────────────────────────────────────────────────────────

func fileContentHash(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(data)
	return fmt.Sprintf("%x", h), nil
}

func looksLikeText(data []byte) bool {
	check := data
	if len(check) > 512 {
		check = check[:512]
	}
	for _, b := range check {
		if b == 0 {
			return false
		}
	}
	return true
}

// ── search_codebase tool ───────────────────────────────────────────────────

// SearchCodebase is an exported wrapper for the agentic search tool.
// It queries the RAG index for relevant code chunks and returns a formatted string.
func (r *RAGIndex) SearchCodebase(ctx context.Context, query string, topK int) string {
	if r == nil {
		return "RAG is not enabled — provide DATABASE_URL in .env and restart"
	}
	if query == "" {
		return "error: query is required"
	}
	if topK <= 0 || topK > 20 {
		topK = 6
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	chunks, err := r.Query(ctx, query, topK)
	if err != nil {
		return fmt.Sprintf("search error: %v", err)
	}
	if len(chunks) == 0 {
		return "No relevant code found for query: " + query
	}

	return FormatContextBrief(chunks)
}
