# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Repository layout

```
deepclaude/
├── go/           ← Go module root (module name: deepseek-flash), all source lives in go/cmd/
├── bin/          ← compiled binaries (gitignored)
├── config/       ← .env, mcp.json, settings.json (gitignored; see *.example files)
├── scripts/      ← standalone Node.js utilities (browser automation, site checks)
└── wallpapers/   ← images used by the agent
```

The Go module (`go/go.mod`) targets **Go 1.26.3**. All Go source is `package main` inside `go/cmd/`.

## Build & run

```bash
# From go/
go build -o ../bin/tinkerbot ./cmd/...
../bin/tinkerbot

# Run without building
go run ./cmd/...

# Run tests (PDF generation test writes to go/cmd/pdf-output/)
cd go && go test ./cmd/...

# Run a single test
cd go && go test ./cmd/... -run TestGeneratePDFs
```

The binary is a terminal UI (TUI); it needs a real terminal — not a pipe.

## Configuration

Copy `go/config/.env.example` → `go/config/.env` and fill in at minimum:

| Var | Required | Purpose |
|-----|----------|---------|
| `DEEPSEEK_API_KEY` | yes | DeepSeek streaming API |
| `DATABASE_URL` | no | PostgreSQL + pgvector (enables RAG) |
| `OPENAI_API_KEY` | no | OpenAI embeddings; falls back to Ollama if absent |
| `BRAVE_API_KEY` | no | Brave Search MCP server |

Copy `go/config/mcp.json.example` → `go/config/mcp.json` to configure MCP servers and RAG.

Env files are searched in order: `go/.env` → `go/config/.env` (first wins).

## Architecture

> Read `go/AGENTS.md` for the deep-dive on every subsystem. This section is the 30-second version.

The app is a **Bubble Tea TUI** wrapping a **streaming DeepSeek agent**:

- **`model.go`** — all UI state; every event flows `tea.Msg → Update() → (model, []tea.Cmd) → View()`. No global mutable state.
- **`agent.go`** — sends API requests, dispatches tool calls, streams `StreamEvent`s (`EvChunk`, `EvToolCall`, `EvToolResult`, `EvRAGContext`, `EvThinking`, `EvDone`, `EvError`) through a buffered channel back to the TUI.
- **`rag.go`** — 5-stage RAG: semantic chunking → hybrid search (pgvector + tsvector + keyword) → query expansion → multi-hop → reranking. Needs `DATABASE_URL`.
- **`mcp.go` / `mcp_cache.go`** — MCP client; tool schemas are cached 24 h in `.mcp-cache/`.
- **`kanban_server.go` + `kanban_store.go` + `kanban_templates.go`** — HTTP Kanban board at `http://localhost:7373/kanban/` (DaisyUI dark + htmx 4). Tasks persist to `go/kanban_tasks.json`.
- **`tools.go`** — built-in agent tools: `read_file`, `write_file`, `run_command`, `http_get`, `screenshot`, `search_codebase`, `kanban_*`, `set_activity`.
- **`agents.go`** — specialist persona profiles (system prompts). `allProfiles` slice drives `/agent` selection.
- **`commands.go`** — slash command registry. `execSlashCommand()` in `model.go` handles dispatch.

### Change-log anti-revert guard
After every `write_file` tool call, the agent records the path. That list is prepended to every subsequent API call so the model never overwrites in-session edits with stale RAG content. `/clear` resets both conversation history and the change log.

## Extending the app

| Task | Files to touch |
|------|----------------|
| New agent persona | `agents.go` (add profile + append to `allProfiles`), `commands.go` (add `/agent <name>`) |
| New built-in tool | `tools.go` (`getTools()` + `dispatchBuiltinTool()`) |
| New slash command | `commands.go` (registry), `model.go` (`execSlashCommand()`) |
| New setting | `settings.go` (struct + `LoadSettings()`), `commands.go`, `model.go`, wire in `initialModel()` |

## Theme

Red accent: `#FF6B6B` (primary), `#E53E3E` (active borders). All style vars are at the top of `model.go`.
