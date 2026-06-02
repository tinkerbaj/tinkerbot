package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/joho/godotenv"
)

const (
	ansiRed   = "\033[31m"
	ansiGreen = "\033[32m"
	ansiDim   = "\033[2m"
	ansiReset = "\033[0m"
	ansiBold  = "\033[1m"
)

func printRAGDiff(file string, done, total, added, removed int, diffs []ChunkDiff) {
	sign := ""
	if added > 0 || removed > 0 {
		sign = fmt.Sprintf("  %s+%d%s/%s-%d%s", ansiGreen, added, ansiReset, ansiRed, removed, ansiReset)
	}
	fmt.Printf("    [%d/%d] %s%s%s%s\n", done, total, ansiBold, filepath.Base(file), ansiReset, sign)

	for _, d := range diffs {
		if d.Op == '+' {
			fmt.Printf("      %s+ lines %d–%d%s\n", ansiGreen, d.StartLine, d.EndLine, ansiReset)
		} else {
			fmt.Printf("      %s- lines %d–%d%s\n", ansiRed, d.StartLine, d.EndLine, ansiReset)
		}
		lines := strings.Split(strings.TrimRight(d.Text, "\n"), "\n")
		const maxLines = 4
		shown := lines
		extra := 0
		if len(lines) > maxLines {
			shown = lines[:maxLines]
			extra = len(lines) - maxLines
		}
		color := ansiGreen
		prefix := "+"
		if d.Op == '-' {
			color = ansiRed
			prefix = "-"
		}
		for _, l := range shown {
			fmt.Printf("        %s%s %s%s\n", color, prefix, l, ansiReset)
		}
		if extra > 0 {
			fmt.Printf("        %s  … %d more line(s)%s\n", ansiDim, extra, ansiReset)
		}
	}
}

func reportProjectContext() {
	candidates := []string{"AGENTS.md", "CLAUDE.md", "README.md"}
	searchDirs := []string{"."}
	if abs, err := filepath.Abs("."); err == nil {
		p1 := filepath.Dir(abs)
		if p1 != abs {
			searchDirs = append(searchDirs, p1)
		}
	}
	seen := map[string]bool{}
	var found []string
	for _, dir := range searchDirs {
		for _, name := range candidates {
			path := filepath.Join(dir, name)
			abs, _ := filepath.Abs(path)
			if seen[abs] {
				continue
			}
			if info, err := os.Stat(path); err == nil && info.Size() > 0 {
				seen[abs] = true
				rel, _ := filepath.Rel(".", path)
				found = append(found, rel)
			}
		}
	}
	if len(found) == 0 {
		fmt.Printf("  📄 No project context files found (AGENTS.md / CLAUDE.md)\n")
	} else {
		fmt.Printf("  📄 Project context: %s\n", strings.Join(found, ", "))
	}
}

func printLogo() {
	hi := "\033[91m" // bright red
	lo := "\033[31m" // red
	bld := "\033[1m"
	rst := "\033[0m"

	fmt.Println()
	fmt.Printf("  %s  ,--.   ,--.%s\n", hi, rst)
	fmt.Printf("  %s /    '-'    \\%s\n", hi, rst)
	fmt.Printf("  %s|  /~\\ /~\\   |%s\n", lo, rst)
	fmt.Printf("  %s|  \\_/ \\_/   |%s\n", lo, rst)
	fmt.Printf("  %s \\    ___    /%s\n", lo, rst)
	fmt.Printf("  %s  '---   ---'%s\n", lo, rst)
	fmt.Printf("  %s      | |%s\n", lo, rst)
	fmt.Printf("  %s      '-'%s\n", lo, rst)
	fmt.Println()
	fmt.Printf("  %s%stinkerbot%s\n", bld, hi, rst)
	fmt.Printf("  %sAI Coding Agent%s\n\n", lo, rst)
}

func main() {
	// Try .env in current dir, then config/.env (go/config layout).
	if godotenv.Load() != nil {
		_ = godotenv.Load(filepath.Join("config", ".env"))
	}
	apiKey := os.Getenv("DEEPSEEK_API_KEY")
	if apiKey == "" {
		fmt.Fprintln(os.Stderr, "Error: DEEPSEEK_API_KEY not set. Add it to .env or config/.env")
		os.Exit(1)
	}

	InitWeatherLocation()

	// Redirect log output to tinkerbot.log so background-goroutine errors
	// don't corrupt the TUI. Silently discard if the file can't be opened.
	if lf, err := os.OpenFile("tinkerbot.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		log.SetOutput(lf)
	} else {
		log.SetOutput(io.Discard)
	}

	printLogo()

	// ── Settings & shell caps ─────────────────────────────────────────────────
	fmt.Println("  Starting up...")
	reportProjectContext()
	settings := LoadSettings()
	caps := LoadOrProbeShellCaps(settings)
	shellCtx := BuildShellContext(caps)
	fmt.Printf("  %s\n", ShellCapsStatus(caps))

	// ── MCP servers ──────────────────────────────────────────────────────────
	mcpClients, mcpTools, err := LoadMCPConfig(resolveMCPPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: MCP config error: %v\n", err)
	}
	if len(mcpClients) == 0 && err == nil {
		fmt.Println("  No mcp.json found — running with built-in tools only.")
	}

	// ── Browser / Screenshot ────────────────────────────────────────────────
	browserInfo := BrowserInfo()
	fmt.Printf("  📷 Browser: %s\n", browserInfo)

	// ── RAG ──────────────────────────────────────────────────────────────────
	var rag *RAGIndex
	ragCfg := loadRAGConfig(resolveMCPPath())
	if ragCfg != nil && ragCfg.Enabled {
		ragCfg.applyDefaults()

		if envDB := os.Getenv("DATABASE_URL"); envDB != "" {
			ragCfg.DatabaseURL = envDB
		}
		if envOAI := os.Getenv("OPENAI_API_KEY"); envOAI != "" {
			ragCfg.OpenAIApiKey = envOAI
		}

		idx, err := NewRAGIndex(context.Background(), *ragCfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  ✗ RAG init error: %v\n    → Provide DATABASE_URL and ensure Postgres is running\n", err)
		} else {
			fmt.Printf("  Checking RAG service...\n")
			if err := idx.Ping(); err != nil {
				fmt.Fprintf(os.Stderr, "  ✗ RAG unavailable: %v\n", err)
			} else {
				fmt.Printf("  ✓ RAG ready · indexing .\n")
				start := time.Now()
				added, removed, err := idx.IndexDirectory(context.Background(), ".", printRAGDiff)
				if err != nil {
					fmt.Fprintf(os.Stderr, "  ✗ RAG index error: %v\n", err)
				} else {
					if added > 0 || removed > 0 {
						fmt.Printf("  ✓ RAG +%d/-%d chunks in %.1fs · %s\n",
							added, removed, time.Since(start).Seconds(), idx.Stats())
					} else {
						fmt.Printf("  ✓ RAG index up to date · %s\n", idx.Stats())
					}
					rag = idx
				}
			}
		}
	}

	// ── Live price feed (Binance WebSocket) ─────────────────────────────────
	StartBinanceFeed([]string{"BTCUSDT", "ETHUSDT"})

	// ── Kanban board (web UI) ─────────────────────────────────────────────
	StartKanbanServer()
	defer StopKanbanServer()

	// ── TUI ──────────────────────────────────────────────────────────────────
	p := tea.NewProgram(
		initialModel(apiKey, mcpClients, mcpTools, rag, settings, shellCtx),
		tea.WithAltScreen(),
	)
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	for _, c := range mcpClients {
		c.Close()
	}
}

// loadRAGConfig extracts the RAG config from mcp.json without starting MCP servers.
func loadRAGConfig(path string) *RAGConfig {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var cfg MCPConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil
	}
	return cfg.RAG
}
