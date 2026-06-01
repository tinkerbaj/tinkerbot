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
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"github.com/sashabaranov/go-openai"
)

// ── config ─────────────────────────────────────────────────────────────────

type RAGConfig struct {
	Enabled        bool     `json:"enabled"`
	DatabaseURL    string   `json:"databaseURL"`
	OpenAIApiKey   string   `json:"openaiApiKey"`
	EmbeddingURL   string   `json:"embeddingURL"`   // default: http://localhost:11434/v1
	EmbeddingModel string   `json:"embeddingModel"` // default: nomic-embed-text
	ChunkLines     int      `json:"chunkLines"`     // lines per chunk, default: 60
	OverlapLines   int      `json:"overlapLines"`   // overlap, default: 15
	TopK           int      `json:"topK"`           // results per query, default: 5
	Extensions     []string `json:"extensions"`     // file extensions to index
}

func (c *RAGConfig) applyDefaults() {
	if c.EmbeddingURL == "" {
		c.EmbeddingURL = "http://localhost:11434/v1"
	}
	if c.EmbeddingModel == "" {
		c.EmbeddingModel = "nomic-embed-text"
	}
	if c.ChunkLines == 0 {
		c.ChunkLines = 60
	}
	if c.OverlapLines == 0 {
		c.OverlapLines = 15
	}
	if c.TopK == 0 {
		c.TopK = 5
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
	ID        string    `json:"id"`
	FilePath  string    `json:"filePath"`
	StartLine int       `json:"startLine"`
	EndLine   int       `json:"endLine"`
	Text      string    `json:"text"`
	Vector    []float32 `json:"vector,omitempty"`
}

// ChunkDiff records one added or removed chunk for display.
type ChunkDiff struct {
	Op        byte // '+' added, '-' removed
	StartLine int
	EndLine   int
	Text      string
}

// ── RAGIndex ────────────────────────────────────────────────────────────────

type RAGIndex struct {
	cfg  RAGConfig
	db   *pgxpool.Pool
	http *http.Client
	oai  *openai.Client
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

func (r *RAGIndex) initDB(ctx context.Context) error {
	_, err := r.db.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS vector")
	if err != nil {
		return err
	}

	_, err = r.db.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS rag_chunks (
			id TEXT PRIMARY KEY,
			file_path TEXT NOT NULL,
			file_hash TEXT NOT NULL,
			start_line INT NOT NULL,
			end_line INT NOT NULL,
			text_content TEXT NOT NULL,
			embedding vector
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

// ── indexing ───────────────────────────────────────────────────────────────

// IndexDirectory indexes only changed chunks, leaving untouched chunks in place.
// progress receives per-file stats and the chunk diffs for display.
// Returns (chunksAdded, chunksDeleted, error).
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
			case ".git", "node_modules", "vendor", ".rag", "dist", "build", "__pycache__":
				return filepath.SkipDir
			}
			return nil
		}
		if extSet[filepath.Ext(path)] {
			files = append(files, path)
		}
		return nil
	})

	// Load file-level hashes from DB for quick skip of unchanged files.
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
	id        string
	startLine int
	endLine   int
	text      string
}

// indexFile diffs at chunk level: only embeds new chunks, only deletes stale ones.
// Returns (chunksAdded, chunksDeleted, diffs, error).
func (r *RAGIndex) indexFile(ctx context.Context, path string, fileHash string) (added, removed int, diffs []ChunkDiff, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, nil, err
	}
	if !looksLikeText(data) {
		return 0, 0, nil, nil
	}

	newChunks := splitIntoChunks(path, string(data), r.cfg.ChunkLines, r.cfg.OverlapLines)

	newIDs := make(map[string]bool, len(newChunks))
	for _, c := range newChunks {
		newIDs[c.ID] = true
	}

	// Load existing chunks with their text so we can show removed content in the diff.
	rows, qErr := r.db.Query(ctx,
		"SELECT id, start_line, end_line, text_content FROM rag_chunks WHERE file_path = $1", path)
	existing := make(map[string]storedChunk)
	if qErr == nil {
		for rows.Next() {
			var sc storedChunk
			if rows.Scan(&sc.id, &sc.startLine, &sc.endLine, &sc.text) == nil {
				existing[sc.id] = sc
			}
		}
		rows.Close()
	}

	// Delete stale chunks and record as '-' diffs.
	for id, sc := range existing {
		if !newIDs[id] {
			if _, delErr := r.db.Exec(ctx, "DELETE FROM rag_chunks WHERE id = $1", id); delErr == nil {
				removed++
				diffs = append(diffs, ChunkDiff{Op: '-', StartLine: sc.startLine, EndLine: sc.endLine, Text: sc.text})
			}
		}
	}

	// Embed and insert new chunks, record as '+' diffs.
	for _, c := range newChunks {
		if _, ok := existing[c.ID]; ok {
			continue // unchanged — skip
		}
		vec, embErr := r.embed(ctx, c.Text)
		if embErr != nil {
			return added, removed, diffs, embErr
		}
		_, insErr := r.db.Exec(ctx, `
			INSERT INTO rag_chunks (id, file_path, file_hash, start_line, end_line, text_content, embedding)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (id) DO NOTHING
		`, c.ID, path, fileHash, c.StartLine, c.EndLine, c.Text, pgvector.NewVector(vec))
		if insErr != nil {
			return added, removed, diffs, insErr
		}
		added++
		diffs = append(diffs, ChunkDiff{Op: '+', StartLine: c.StartLine, EndLine: c.EndLine, Text: c.Text})
	}

	// Sort diffs by line number for readable output.
	sort.Slice(diffs, func(i, j int) bool { return diffs[i].StartLine < diffs[j].StartLine })

	return added, removed, diffs, nil
}

// ── retrieval ──────────────────────────────────────────────────────────────

func (r *RAGIndex) Query(ctx context.Context, query string, topK int) ([]*Chunk, error) {
	if topK <= 0 {
		topK = r.cfg.TopK
	}

	qVec, err := r.embed(ctx, query)
	if err != nil {
		return nil, err
	}

	// pgvector <=> is cosine distance
	rows, err := r.db.Query(ctx, `
		SELECT id, file_path, start_line, end_line, text_content
		FROM rag_chunks
		ORDER BY embedding <=> $1
		LIMIT $2
	`, pgvector.NewVector(qVec), topK)

	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var chunks []*Chunk
	for rows.Next() {
		var c Chunk
		if err := rows.Scan(&c.ID, &c.FilePath, &c.StartLine, &c.EndLine, &c.Text); err != nil {
			continue
		}
		chunks = append(chunks, &c)
	}

	return chunks, nil
}

func FormatContext(chunks []*Chunk) string {
	if len(chunks) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("─── Retrieved codebase context ───\n\n")
	for _, c := range chunks {
		fmt.Fprintf(&sb, "// %s  lines %d–%d\n", c.FilePath, c.StartLine, c.EndLine)
		sb.WriteString(c.Text)
		if !strings.HasSuffix(c.Text, "\n") {
			sb.WriteByte('\n')
		}
		sb.WriteString("\n")
	}
	sb.WriteString("─── End of context ───\n")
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
			Model: openai.SmallEmbedding3, // text-embedding-3-small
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

	// Fallback to local Ollama API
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

func splitIntoChunks(filePath, text string, chunkLines, overlapLines int) []*Chunk {
	lines := strings.Split(text, "\n")
	step := chunkLines - overlapLines
	if step <= 0 {
		step = chunkLines
	}
	var chunks []*Chunk
	for start := 0; start < len(lines); start += step {
		end := start + chunkLines
		if end > len(lines) {
			end = len(lines)
		}
		body := strings.Join(lines[start:end], "\n")
		if strings.TrimSpace(body) == "" {
			if end >= len(lines) {
				break
			}
			continue
		}
		h := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s", filePath, start, body)))
		chunks = append(chunks, &Chunk{
			ID:        fmt.Sprintf("%x", h)[:16],
			FilePath:  filePath,
			StartLine: start + 1,
			EndLine:   end,
			Text:      body,
		})
		if end >= len(lines) {
			break
		}
	}
	return chunks
}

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
