# tinkerbaj — Project Context

> Read this file at the start of every session before touching any code.

## What Is This?

tinkerbaj is an AI coding agent with a terminal UI (TUI) built in Go.
It streams responses from the DeepSeek V4 API, supports autonomous "dream" mode,
has a vector-DB RAG system, live Binance price feed, and specialist agent personas.

## Project Layout

```
deepclaude/                              ← project root
├── go/                                  ← Go module root
│   ├── cmd/                             ← all Go source (package main)
│   │   ├── main.go                      ← startup: env, settings, RAG, MCP, TUI launch
│   │   ├── model.go                     ← Bubble Tea model: UI state, event loop, rendering
│   │   ├── agent.go                     ← AI agent: streaming, tool dispatch, RAG, change log
│   │   ├── agents.go                    ← agent profiles (personas with system prompts)
│   │   ├── tools.go                     ← built-in tools: read/write/run/http_get/screenshot
│   │   ├── commands.go                  ← slash command registry (/ menu)
│   │   ├── settings.go                  ← AppSettings + ShellCaps, persisted to JSON
│   │   ├── rag.go                       ← RAG: semantic chunking, hybrid search, reranking
│   │   ├── price.go                     ← Binance WebSocket live price feed
│   │   ├── browser.go                   ← headless Chromium screenshot (chromedp)
│   │   ├── mcp.go                       ← MCP server client (Model Context Protocol)
│   │   ├── mcp_cache.go                 ← MCP tool schema cache (24h TTL)
│   │   ├── skills.go                    ← /skill command system (markdown prompt files)
│   │   ├── startup.go                   ← startup orchestration: load config, init services
│   │   ├── console_windows.go           ← Windows console helpers
│   │   ├── memory.go                    ← lesson/feedback memory persistence
│   │   ├── lofi.go                      ← /lofi command
│   │   ├── kanban_store.go              ← Kanban task model & JSON persistence
│   │   ├── kanban_server.go             ← Kanban HTTP server & routing
│   │   └── kanban_templates.go          ← Kanban HTML templates (DaisyUI + htmx)
│   ├── go.mod                           ← module: deepseek-flash, Go 1.26.3
│   ├── go.sum
│   ├── docs/                            ← business research & reports
│   │   ├── marketing/
│   │   ├── reports/
│   │   └── seo/
│   ├── settings.json                    ← persisted: model, thinking, OS
│   ├── shell_caps.json                  ← cached: which shell commands are available
│   ├── kanban_tasks.json                ← Kanban board persistent data
│   ├── .gitignore
│   └── AGENTS.md                        ← this file
├── bin/                                 ← compiled binaries
│   ├── tinkerbaj.exe
│   ├── tinkerbaj_test.exe
│   ├── cmd.exe
│   └── deepseek-flash.exe
├── config/                              ← configuration files
│   ├── .env
│   ├── .env.example
│   ├── mcp.json
│   ├── mcp.json.example
│   ├── settings.json
│   └── shell_caps.json
├── scripts/                             ← utility scripts (JS, PDF generators)
├── wallpapers/                          ← wallpaper images
├── .claude/                             ← Claude AI config
└── .mcp-cache/                          ← MCP server cache
```

## Build & Run

```powershell
# From go/ directory:
cd go
go build -o ../bin/tinkerbaj.exe ./cmd/...
../bin/tinkerbaj.exe

# Or run directly without compiling:
go run ./cmd/...

# Build and immediately run:
go build ./cmd/... && ./cmd.exe
```

## Key Architecture Patterns

### Bubble Tea Event Loop
All UI state lives in the `model` struct (`model.go`).
Every event flows: `tea.Msg → Update() → (model, []tea.Cmd) → View()`
Nothing mutates global state — everything goes through Bubble Tea messages.

### Agent Streaming
`agent.ChatStream(ctx, prompt, ch)` runs in a goroutine and sends `StreamEvent`s
through a buffered channel. The TUI listens via `listenForEvent()` Cmd, which
re-subscribes after each event (perpetual listen loop).

Event types: `EvChunk` (text), `EvToolCall`, `EvToolResult`, `EvRAGContext`,
`EvThinking` (reasoning), `EvDone`, `EvError`.

### Change Log (Anti-Revert)
After every `write_file`, `agent.logChange(path)` records the file.
This list is prepended to every subsequent API call:
```
FILES MODIFIED THIS SESSION (authoritative — do not revert):
• modified go/cmd/model.go
```
So the model never overwrites a user-requested change with stale RAG content.

### RAG (Retrieval Augmented Generation)
Five-stage retrieval pipeline built on PostgreSQL + pgvector:

1. **Semantic chunking** — splits files at function/method/type/class/section boundaries instead of fixed line counts. Go, Python, Markdown, and JSON have language-aware chunkers; everything else uses paragraph-based chunking.
2. **Hybrid search** — combines vector cosine similarity (pgvector `<=>`) with PostgreSQL full-text search (`ts_rank` on `tsvector`) and keyword overlap scoring. Configurable weights.
3. **Query expansion** — generates 2–3 search variants (original query, keyword-extracted, significant-terms) and merges results with scoring boosts for cross-variant matches.
4. **Multi-hop retrieval** — first pass searches file summaries to find relevant files, second pass drills into those files' chunks for precise results.
5. **Reranking** — after initial retrieval, computes combined score = vectorWeight × vec_sim + textWeight × ts_rank + keywordWeight × keyword_overlap. Deduplicates overlapping chunks, sorts by relevance.

Chunk metadata includes: `symbol_name` (function/type/section name), `symbol_type` (func/method/class/section), and `language` — all displayed in context headers.

Context is formatted with relevance scores and truncated to a token budget before injection.

**Agentic RAG**: the model can also call `search_codebase(query, top_k)` at any time during a conversation to retrieve additional context when needed.

### Binance WebSocket
`StartBinanceFeed()` opens `wss://stream.binance.com:9443/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker`
and sends `priceTickMsg` through a channel. The Bubble Tea model subscribes via
`WaitForPrice()` Cmd and re-subscribes after each tick.

## Settings (settings.json)

| Field | Values | Default |
|-------|--------|---------|
| `model` | `deepseek-v4-flash` · `deepseek-v4-pro` | `deepseek-v4-flash` |
| `thinking` | `true` · `false` | `false` |
| `thinking_effort` | `low` · `medium` · `high` | `medium` |
| `os` | `windows` · `linux` | auto-detected |

## Slash Commands

| Command | Effect |
|---------|--------|
| `/model deepseek-v4-flash` | Fast, cheap model |
| `/model deepseek-v4-pro` | More capable model |
| `/thinking` | Toggle reasoning on/off |
| `/thinking low\|medium\|high` | Set effort level |
| `/agent <name>` | Switch persona |
| `/agents` | List all personas |
| `/clear` | Reset conversation + change log |
| `/dream` | Toggle autonomous mode (Ctrl+D) |
| `/settings` | Show all settings |
| `/settings probe` | Re-scan available shell commands |
| `/skill <name>` | Run a skill prompt |
| `/skills` | List available skills |

## Available Agent Personas

| Name | Description |
|------|-------------|
| `default` | General coding assistant (this prompt) |
| `go` | Senior Go engineer |
| `frontend` | HTML/CSS/JS, accessibility, Core Web Vitals |
| `react` | React 18+, TypeScript strict |
| `seo` | Technical SEO, structured data |
| `designer` | UI/UX, design systems |
| `devops` | Docker, Kubernetes, Terraform, CI/CD |
| `security` | OWASP Top 10, threat modeling, pen testing |
| `python` | FastAPI, async, type hints, testing |
| `leadresearch` | B2B lead research, prospect profiling |
| `trip` | Trip planning with maps and reviews |
| `chess` | Interactive chess coach with live board |
| `crypto` | Crypto research: Binance API, DeFiLlama, on-chain |

## Adding Things

### New agent persona
1. Add `var profileX = &AgentProfile{...}` in `agents.go`
2. Add `profileX` to `allProfiles` slice at top of `agents.go`
3. Add `/agent <name>` entry to `allCommands` in `commands.go`

### New built-in tool
1. Add `makeTool(...)` entry in `getTools()` in `tools.go`
2. Add `case "tool_name": return toolFn(...)` in `dispatchBuiltinTool()`
3. Implement `func toolFn(...) string` in `tools.go`

### New slash command
1. Add `&SlashCommand{...}` to `allCommands` in `commands.go`
2. Add `case strings.HasPrefix(v, "/cmd"):` handler in `execSlashCommand()` in `model.go`

### New setting
1. Add field to `AppSettings` in `settings.go`
2. Handle default/migration in `LoadSettings()`
3. Add slash command + handler in `commands.go` / `model.go`
4. Wire into agent via `ag.SetX()` in `initialModel()` in `model.go`

## Environment Variables

```
DEEPSEEK_API_KEY   required — DeepSeek API key
DATABASE_URL       optional — PostgreSQL connection string (enables RAG)
OPENAI_API_KEY     optional — use OpenAI embeddings instead of local Ollama
```

Loaded from: `.env` → `../config/.env` → `config/.env` (first found wins).

## Common Binance API Calls (for crypto agent)

```
# 24h ticker
http_get "https://api.binance.com/api/v3/ticker/24hr?symbol=BTCUSDT"

# 30-day OHLCV candles
http_get "https://api.binance.com/api/v3/klines?symbol=BTCUSDT&interval=1d&limit=30"

# Order book
http_get "https://api.binance.com/api/v3/depth?symbol=BTCUSDT&limit=10"

# DeFiLlama protocol TVL
http_get "https://api.llama.fi/protocol/uniswap"
```

## Theme

Red color scheme. Primary accent: `#FF6B6B` (bright red). Active borders: `#E53E3E`.
All styles are in the `var (...)` block at the top of `model.go`.
To change the theme, edit those color hex values and rebuild.

## Known Behaviors

- **Ctrl+C once** while streaming → interrupts the current response (context cancelled)
- **Ctrl+C twice** (or once when idle) → quits the app
- **Ctrl+D** → toggle dream (autonomous) mode
- **Ctrl+O** → toggle dim/gray line visibility
- **/clear** → resets conversation history AND the change log
- RAG re-indexes a file immediately after `write_file` succeeds
- Balance is fetched from DeepSeek API on startup and after each completed turn

## Kanban Board

A web-based Kanban board runs at http://localhost:7373/kanban/ when the app starts.

### Features
- Three columns: Backlog, In Progress, Done
- Create tasks via the web UI (+ New Task button) or via agent tools
- Move tasks between columns with one click
- Delete tasks with the X button
- Activity bar shows what the agent is currently working on (updates every 5s)
- Tasks persist to kanban_tasks.json
- Uses DaisyUI (dark theme), htmx 4 for interactivity, Tailwind CSS

### Agent Tools
| Tool | Description |
|------|-------------|
| kanban_add_task | Add a task to the backlog |
| kanban_list_tasks | List tasks, optionally filtered by status |
| kanban_move_task | Move a task to a different column |
| set_activity | Update what the agent is currently working on |
| search_codebase | Search the codebase via RAG vector DB (agentic retrieval) |

### Architecture
cmd/kanban_store.go - Task model, store, persistence
cmd/kanban_templates.go - HTML with DaisyUI + htmx 4
cmd/kanban_server.go - HTTP server, routing, handlers
