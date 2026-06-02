package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	openai "github.com/sashabaranov/go-openai"
)

func getTools() []openai.Tool {
	return []openai.Tool{
		makeTool("read_file", "Read a file's contents. For large files use start_line/end_line to read a specific range.", schema(
			props{
				"path":       strParam("File path to read"),
				"start_line": strParam("Optional: first line to read (1-based). Use with end_line to read a range."),
				"end_line":   strParam("Optional: last line to read (inclusive, 1-based). Omit to read to end of file."),
			},
			[]string{"path"},
		)),
		makeTool("write_file", "Write content to a file, creating parent dirs if needed", schema(
			props{
				"path":    strParam("Destination file path"),
				"content": strParam("Content to write"),
			},
			[]string{"path", "content"},
		)),
		makeTool("run_command", "Execute a shell command and return combined stdout+stderr", schema(
			props{"command": strParam("Shell command to run")},
			[]string{"command"},
		)),
		makeTool("list_directory", "List files and subdirectories at a path", schema(
			props{"path": strParam("Directory path — use '.' for current")},
			[]string{"path"},
		)),
		makeTool("search_files", "Search for a text pattern across files in a directory", schema(
			props{
				"pattern":   strParam("Text to search for (case-insensitive)"),
				"directory": strParam("Directory to search in"),
				"extension": strParam("Filter by file extension e.g. '.go' (optional)"),
			},
			[]string{"pattern", "directory"},
		)),
		makeTool("fetch_page", "Render a URL in a headless browser and return its visible text content. Use for web pages that need JavaScript to load (news sites, product pages, documentation, etc.). For REST APIs that return JSON, use http_get instead.", schema(
			props{"url": strParam("The full URL to fetch (include https://)")},
			[]string{"url"},
		)),
		makeTool("http_get", "Make an HTTP request to any URL. Returns the response body. Supports GET, POST, PUT, PATCH, DELETE with optional JSON body and custom headers.", schema(
			props{
				"url":     strParam("Full URL including query parameters"),
				"method":  strParam("HTTP method: GET (default), POST, PUT, PATCH, DELETE"),
				"body":    strParam("Request body for POST/PUT/PATCH — usually a JSON string"),
				"headers": strParam(`Extra request headers as a JSON object, e.g. {"Authorization":"Bearer token","X-Custom":"value"}`),
			},
			[]string{"url"},
		)),
		makeTool("kanban_add_task", "Add a task to the Kanban board backlog. The Kanban board is visible at http://localhost:7373/kanban/", schema(
			props{
				"title":       strParam("Task title — short, descriptive"),
				"description": strParam("Optional task description or details"),
			},
			[]string{"title"},
		)),
		makeTool("kanban_list_tasks", "List all tasks on the Kanban board, optionally filtered by status (backlog, in_progress, done)", schema(
			props{
				"status": strParam("Optional filter: 'backlog', 'in_progress', or 'done'. Empty = all tasks."),
			},
			[]string{},
		)),
		makeTool("kanban_move_task", "Move a task to a different column on the Kanban board", schema(
			props{
				"task_id": strParam("The task ID (e.g. 'task-0', 'task-1')"),
				"status":  strParam("Target status: 'backlog', 'in_progress', or 'done'"),
			},
			[]string{"task_id", "status"},
		)),
		makeTool("kanban_add_comment", "Add a comment to a Kanban task. Use this when you finish working on a task to record what you did: file paths changed, commands run, decisions made, or any notes useful for review.", schema(
			props{
				"task_id": strParam("The task ID (e.g. 'task-0', 'task-1')"),
				"comment": strParam("The comment text — be specific: include file paths, what changed, why, and any follow-up needed"),
			},
			[]string{"task_id", "comment"},
		)),
		makeTool("set_activity", "Update what you (the agent) are currently working on. This is shown on the Kanban board in the activity bar.", schema(
			props{
				"activity": strParam("What you are currently doing — a short phrase like 'Reading project files...', 'Fixing bug in main.go', 'Researching API docs'"),
			},
			[]string{"activity"},
		)),
		makeTool("patch_file", "Make a precise, targeted edit to a file by replacing an exact string. ALWAYS prefer this over write_file when making small changes to an existing file — it is safer, faster, and only touches what you intend to change. old_string must appear EXACTLY once in the file.", schema(
			props{
				"path":       strParam("Path of the file to edit"),
				"old_string": strParam("The exact text to replace — must appear exactly once in the file. Include 2-3 surrounding lines of context to ensure uniqueness. Must match byte-for-byte including whitespace and indentation."),
				"new_string": strParam("The replacement text. Pass empty string to delete old_string entirely."),
			},
			[]string{"path", "old_string"},
		)),
		makeTool("append_file", "Append text to the end of a file (creating it if needed). Safer than write_file for logs, lists, and incrementally built files.", schema(
			props{
				"path":    strParam("File path to append to"),
				"content": strParam("Text to append"),
			},
			[]string{"path", "content"},
		)),
		makeTool("delete_file", "Delete a file from disk. Refuses to delete system-directory paths.", schema(
			props{"path": strParam("File path to delete")},
			[]string{"path"},
		)),
		makeTool("move_file", "Move or rename a file or directory. Both paths must be on the same filesystem.", schema(
			props{
				"src": strParam("Source path"),
				"dst": strParam("Destination path"),
			},
			[]string{"src", "dst"},
		)),
		makeTool("glob_files", "Find files matching a glob pattern. Supports ** for recursive directory matching. Returns matching file paths.", schema(
			props{
				"pattern": strParam("Glob pattern. Examples: '**/*.go' (all Go files recursively), '*.json' (JSON in current dir), 'src/**/*.ts' (TypeScript in src/). Use ** for recursive match."),
				"root":    strParam("Root directory to search from. Defaults to '.' (current directory)."),
			},
			[]string{"pattern"},
		)),
		makeTool("search_codebase", "Search the codebase using the RAG vector database. Returns relevant code chunks with file paths, line numbers, and symbol names. Use this to find code related to a specific topic, function, or pattern when you need deeper context.", schema(
			props{
				"query": strParam("Natural language query describing what you're looking for — be specific (e.g. 'how does the RAG index files' or 'where is the Kanban server initialized')"),
				"top_k": strParam("Number of results to return (default 6, max 20)"),
			},
			[]string{"query"},
		)),
		makeTool("generate_pdf", "Generate a professional PDF document from structured markdown content. Supports # headers, ## subheaders, ### subsubheaders, **bold**, - bullet lists, 1. numbered lists, ```code blocks```, |table| rows, and --- horizontal rules. Ideal for: trip itineraries & travel plans, business idea proposals & executive summaries, SEO audit reports & keyword analysis, security audit findings & remediation plans.", schema(
			props{
				"content":  strParam("Markdown-formatted content to render — supports # ## ### headers, **bold**, - bullet lists, 1. numbered lists, ```code``` blocks, |table| rows, --- horizontal rules"),
				"title":    strParam("Document title (appears on the cover page)"),
				"filename": strParam("Optional output filename — if omitted, auto-generates from title + timestamp"),
			},
			[]string{"content", "title"},
		)),

		// ── Process management ────────────────────────────────────────────
		makeTool("background_run", "Start a shell command in the background and return a job ID immediately. Use process_list to check output and status.", schema(
			props{
				"command":         strParam("Shell command to run in background"),
				"timeout_minutes": strParam("Auto-kill after N minutes (default 30)"),
			},
			[]string{"command"},
		)),
		makeTool("kill_process", "Kill a background job by its ID (e.g. bg-1) or by command substring.", schema(
			props{"id_or_name": strParam("Job ID (e.g. 'bg-1') or substring of the command")},
			[]string{"id_or_name"},
		)),
		makeTool("process_list", "List background jobs with status and recent output. Pass a job ID to see full output.", schema(
			props{"filter": strParam("Optional: job ID or command substring. Empty = all jobs.")},
			[]string{},
		)),
		makeTool("get_job_output", "Get recent output of a specific background job.", schema(
			props{"job_id": strParam("Job ID returned by background_run (e.g. 'bg-1')")},
			[]string{"job_id"},
		)),

		// ── Git ──────────────────────────────────────────────────────────
		makeTool("git_status", "Show current git working tree status (modified, staged, untracked files and branch).", schema(
			props{},
			[]string{},
		)),
		makeTool("git_diff", "Show a git diff. Unstaged by default; set staged=true for staged changes.", schema(
			props{
				"target": strParam("Optional file path or commit ref to diff"),
				"staged": strParam("Pass 'true' to see staged (cached) changes"),
			},
			[]string{},
		)),
		makeTool("git_log", "Show recent git commit history.", schema(
			props{"limit": strParam("Number of commits to show (default 20, max 100)")},
			[]string{},
		)),
		makeTool("git_commit", "Stage files and create a git commit.", schema(
			props{
				"message": strParam("Commit message"),
				"files":   strParam("Comma-separated file paths to stage. Empty = stage all changes (git add -A)."),
			},
			[]string{"message"},
		)),

		// ── Web / network ─────────────────────────────────────────────────
		makeTool("web_search", "Search the web via Brave Search API. Requires BRAVE_API_KEY in config/.env.", schema(
			props{
				"query":       strParam("Search query"),
				"num_results": strParam("Number of results (default 5, max 10)"),
			},
			[]string{"query"},
		)),
		makeTool("download_file", "Download a file from a URL to disk.", schema(
			props{
				"url":  strParam("URL to download"),
				"path": strParam("Destination path. Defaults to the filename from the URL."),
			},
			[]string{"url"},
		)),
		makeTool("tcp_check", "Check if a TCP port is reachable on a host.", schema(
			props{
				"host":    strParam("Hostname or IP address"),
				"port":    strParam("Port number, e.g. '5432' or '8080'"),
				"timeout": strParam("Timeout in seconds (default 3)"),
			},
			[]string{"host", "port"},
		)),
		makeTool("take_screenshot", "Take a screenshot of a URL using the headless browser. Returns the saved image path.", schema(
			props{"url": strParam("Full URL to screenshot (include https://)")},
			[]string{"url"},
		)),

		// ── JSON / data ───────────────────────────────────────────────────
		makeTool("json_query", "Query a JSON string with a path expression. Supports .field, .array[0], .[−1], and pipe operators: | length, | keys, | values, | first, | last.", schema(
			props{
				"json_string": strParam("JSON string to query"),
				"path":        strParam("Path expression, e.g. '.users[0].name' or '.items | length'. Use '.' for the whole document."),
			},
			[]string{"json_string", "path"},
		)),
		makeTool("base64_encode", "Encode text to base64.", schema(
			props{"text": strParam("Text to encode")},
			[]string{"text"},
		)),
		makeTool("base64_decode", "Decode a base64 string back to text.", schema(
			props{"encoded": strParam("Base64-encoded string")},
			[]string{"encoded"},
		)),
		makeTool("hash_file", "Compute the checksum of a file (md5, sha1, or sha256).", schema(
			props{
				"path":      strParam("File path"),
				"algorithm": strParam("md5 | sha1 | sha256 (default sha256)"),
			},
			[]string{"path"},
		)),
		makeTool("diff_files", "Compare two files and show a colorized unified diff.", schema(
			props{
				"path_a": strParam("First file"),
				"path_b": strParam("Second file"),
			},
			[]string{"path_a", "path_b"},
		)),

		// ── System ────────────────────────────────────────────────────────
		makeTool("get_env", "Read the value of an environment variable.", schema(
			props{"key": strParam("Variable name, e.g. DATABASE_URL")},
			[]string{"key"},
		)),
		makeTool("list_env", "List environment variables, optionally filtered by prefix.", schema(
			props{"prefix": strParam("Optional prefix filter, e.g. 'DATABASE' or 'AWS_'")},
			[]string{},
		)),
		makeTool("clipboard_read", "Read the current system clipboard content.", schema(
			props{},
			[]string{},
		)),
		makeTool("grep_regex", "Search files using a full Go regular expression. More powerful than search_files which only does substring matching.", schema(
			props{
				"pattern":   strParam("Go regex pattern, e.g. 'func.*error' or 'TODO|FIXME'"),
				"directory": strParam("Directory to search (default '.')"),
				"extension": strParam("Optional file extension filter, e.g. '.go'"),
			},
			[]string{"pattern"},
		)),
		makeTool("find_todos", "Find TODO, FIXME, HACK, BUG, NOTE, XXX comments across the codebase, grouped by file.", schema(
			props{"directory": strParam("Directory to search (default '.')")},
			[]string{},
		)),

		// ── Archives ──────────────────────────────────────────────────────
		makeTool("zip_files", "Create a zip archive from files or directories.", schema(
			props{
				"paths":  strParam("Comma-separated file/directory paths to include"),
				"output": strParam("Output zip file path"),
			},
			[]string{"paths", "output"},
		)),
		makeTool("unzip_files", "Extract a zip archive to a directory.", schema(
			props{
				"archive": strParam("Path to the .zip file"),
				"dest":    strParam("Destination directory (defaults to archive name without .zip)"),
			},
			[]string{"archive"},
		)),

		// ── Database ──────────────────────────────────────────────────────
		makeTool("sql_query", "Execute a SQL query against the DATABASE_URL PostgreSQL database. Returns results as a formatted table.", schema(
			props{
				"query": strParam("SQL query to execute"),
				"limit": strParam("Max rows to return (default 50, max 500)"),
			},
			[]string{"query"},
		)),
		makeTool("db_schema", "Show the columns of a database table, or list all tables if no name given.", schema(
			props{"table": strParam("Table name to inspect. Leave empty to list all tables.")},
			[]string{},
		)),
	}
}

// ── helpers for building tool definitions cleanly ──────────────────────────

type props = map[string]any

func strParam(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func schema(properties props, required []string) map[string]any {
	return map[string]any{"type": "object", "properties": properties, "required": required}
}

func makeTool(name, desc string, parameters map[string]any) openai.Tool {
	return openai.Tool{
		Type: openai.ToolTypeFunction,
		Function: &openai.FunctionDefinition{
			Name:        name,
			Description: desc,
			Parameters:  parameters,
		},
	}
}

// safePathGuard rejects writes to sensitive system directories.
// It resolves the path to absolute and checks against known system prefixes.
func safePathGuard(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("invalid path: %w", err)
	}
	if runtime.GOOS != "windows" {
		for _, prefix := range []string{"/etc/", "/sys/", "/proc/", "/boot/", "/usr/", "/lib/", "/lib64/", "/bin/", "/sbin/", "/dev/"} {
			if strings.HasPrefix(abs, prefix) {
				return fmt.Errorf("refusing to write to system path %q", abs)
			}
		}
	}
	return nil
}

// ── dispatch ───────────────────────────────────────────────────────────────

// repairControlChars escapes literal newlines/tabs/CRs found inside JSON string
// values. DeepSeek sometimes emits unescaped control characters in large content
// arguments, producing invalid JSON that would otherwise be rejected outright.
func repairControlChars(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inStr := false
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			b.WriteByte(c)
			escaped = false
			continue
		}
		if c == '\\' && inStr {
			b.WriteByte(c)
			escaped = true
			continue
		}
		if c == '"' {
			inStr = !inStr
			b.WriteByte(c)
			continue
		}
		if inStr {
			switch c {
			case '\n':
				b.WriteString(`\n`)
			case '\r':
				b.WriteString(`\r`)
			case '\t':
				b.WriteString(`\t`)
			default:
				b.WriteByte(c)
			}
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func (a *Agent) dispatchBuiltinTool(name, args string) string {
	var p map[string]string
	if err := json.Unmarshal([]byte(args), &p); err != nil {
		fixed := repairControlChars(args)
		if err2 := json.Unmarshal([]byte(fixed), &p); err2 != nil {
			return "error parsing args: " + err.Error()
		}
	}
	switch name {
	case "read_file":
		return toolReadFile(p["path"], p["start_line"], p["end_line"])
	case "write_file":
		return toolWriteFile(p["path"], p["content"])
	case "run_command":
		return toolRunCommand(p["command"])
	case "list_directory":
		return toolListDirectory(p["path"])
	case "search_files":
		return toolSearchFiles(p["pattern"], p["directory"], p["extension"])
	case "fetch_page":
		return a.toolFetchPage(p["url"])
	case "http_get":
		return toolHTTPGet(p["url"], p["method"], p["body"], p["headers"])
	case "kanban_add_comment":
		return toolKanbanAddComment(p["task_id"], p["comment"])
	case "kanban_add_task":
		return toolKanbanAddTask(p["title"], p["description"])
	case "kanban_list_tasks":
		return toolKanbanListTasks(p["status"])
	case "kanban_move_task":
		return toolKanbanMoveTask(p["task_id"], p["status"])
	case "set_activity":
		return toolSetActivity(p["activity"])
	case "patch_file":
		return toolPatchFile(p["path"], p["old_string"], p["new_string"])
	case "append_file":
		return toolAppendFile(p["path"], p["content"])
	case "delete_file":
		return toolDeleteFile(p["path"])
	case "move_file":
		return toolMoveFile(p["src"], p["dst"])
	case "glob_files":
		return toolGlobFiles(p["pattern"], p["root"])
	case "search_codebase":
		return a.searchCodebaseTool(p["query"], p["top_k"])
	case "generate_pdf":
		return toolGeneratePDF(p["title"], p["content"], p["filename"])
	// ── Process management ────────────────────────────────────────────────
	case "background_run":
		return toolBackgroundRun(p["command"], p["timeout_minutes"])
	case "kill_process":
		return toolKillProcess(p["id_or_name"])
	case "process_list":
		return toolProcessList(p["filter"])
	case "get_job_output":
		return toolGetJobOutput(p["job_id"])
	// ── Git ──────────────────────────────────────────────────────────────
	case "git_status":
		return toolGitStatus()
	case "git_diff":
		return toolGitDiff(p["target"], p["staged"])
	case "git_log":
		return toolGitLog(p["limit"])
	case "git_commit":
		return toolGitCommit(p["message"], p["files"])
	// ── Web / network ─────────────────────────────────────────────────────
	case "web_search":
		return toolWebSearch(p["query"], p["num_results"])
	case "download_file":
		return toolDownloadFile(p["url"], p["path"])
	case "tcp_check":
		return toolTCPCheck(p["host"], p["port"], p["timeout"])
	case "take_screenshot":
		return toolTakeScreenshot(p["url"])
	// ── JSON / data ───────────────────────────────────────────────────────
	case "json_query":
		return toolJSONQuery(p["json_string"], p["path"])
	case "base64_encode":
		return toolBase64Encode(p["text"])
	case "base64_decode":
		return toolBase64Decode(p["encoded"])
	case "hash_file":
		return toolHashFile(p["path"], p["algorithm"])
	case "diff_files":
		return toolDiffFiles(p["path_a"], p["path_b"])
	// ── System ────────────────────────────────────────────────────────────
	case "get_env":
		return toolGetEnv(p["key"])
	case "list_env":
		return toolListEnv(p["prefix"])
	case "clipboard_read":
		return toolClipboardRead()
	case "grep_regex":
		return toolGrepRegex(p["pattern"], p["directory"], p["extension"])
	case "find_todos":
		return toolFindTodos(p["directory"])
	// ── Archives ──────────────────────────────────────────────────────────
	case "zip_files":
		return toolZipFiles(p["paths"], p["output"])
	case "unzip_files":
		return toolUnzipFiles(p["archive"], p["dest"])
	// ── Database ──────────────────────────────────────────────────────────
	case "sql_query":
		return toolSQLQuery(p["query"], p["limit"])
	case "db_schema":
		return toolDBSchema(p["table"])
	default:
		return "unknown tool: " + name
	}
}

// ── implementations ────────────────────────────────────────────────────────

// computeDiff returns a Claude Code-style colorized unified diff.
// Shows line-by-line changes with ANSI red for deletions and green for additions,
// framed in a border box with the file path in the header.
// Old content may be empty (new file); new content may be empty (deletion).
func computeDiff(path, oldContent, newContent string) string {
	oldLines := strings.Split(strings.TrimRight(oldContent, "\n"), "\n")
	newLines := strings.Split(strings.TrimRight(newContent, "\n"), "\n")

	// Handle empty cases
	oldEmpty := len(oldContent) == 0 || (len(oldLines) == 1 && oldLines[0] == "")
	newEmpty := len(newContent) == 0 || (len(newLines) == 1 && newLines[0] == "")
	if oldEmpty && newEmpty {
		return ""
	}
	if oldEmpty {
		oldLines = nil
	}
	if newEmpty {
		newLines = nil
	}

	// ── LCS-based line diff ──────────────────────────────────────────────
	// Build LCS table
	n, m := len(oldLines), len(newLines)
	table := make([][]int, n+1)
	for i := 0; i <= n; i++ {
		table[i] = make([]int, m+1)
	}
	for i := 1; i <= n; i++ {
		for j := 1; j <= m; j++ {
			if oldLines[i-1] == newLines[j-1] {
				table[i][j] = table[i-1][j-1] + 1
			} else if table[i-1][j] >= table[i][j-1] {
				table[i][j] = table[i-1][j]
			} else {
				table[i][j] = table[i][j-1]
			}
		}
	}

	// Backtrack: produce diff ops (0=keep, 1=delete, 2=insert)
	type op struct{ kind int; line string }
	ops := make([]op, 0, n+m)
	i, j := n, m
	for i > 0 || j > 0 {
		if i > 0 && j > 0 && oldLines[i-1] == newLines[j-1] {
			ops = append(ops, op{0, oldLines[i-1]})
			i--
			j--
		} else if j > 0 && (i == 0 || table[i][j-1] >= table[i-1][j]) {
			ops = append(ops, op{2, newLines[j-1]})
			j--
		} else {
			ops = append(ops, op{1, oldLines[i-1]})
			i--
		}
	}
	// Reverse to correct order
	for left, right := 0, len(ops)-1; left < right; left, right = left+1, right-1 {
		ops[left], ops[right] = ops[right], ops[left]
	}

	// Count context lines (keep) to decide how many to show
	totalChanges := 0
	for _, o := range ops {
		if o.kind != 0 {
			totalChanges++
		}
	}

	// ── Format output ────────────────────────────────────────────────────
	const maxTotalLines = 40
	const maxContextBefore = 2
	const maxContextAfter = 1

	var sb strings.Builder

	// Build header: "Modified: path" or "Created: path" or "Deleted: path"
	header := "Modified:"
	if oldEmpty && !newEmpty {
		header = "Created:"
	} else if !oldEmpty && newEmpty {
		header = "Deleted:"
	}

	// Calculate border widths
	label := fmt.Sprintf(" %s %s ", header, path)
	borderLen := len(label)
	// Find longest content line for box width
	maxLine := 0
	for _, o := range ops {
		prefix := " "
		if o.kind == 1 {
			prefix = "-"
		} else if o.kind == 2 {
			prefix = "+"
		}
		l := len(prefix) + 1 + len(o.line)
		if l > maxLine {
			maxLine = l
		}
	}
	boxW := borderLen
	if maxLine+4 > boxW {
		boxW = maxLine + 4
	}
	if boxW > 100 {
		boxW = 100
	}
	padding := boxW - borderLen
	if padding < 0 {
		padding = 0
	}

	// ANSI color constants
	const ansiRed = "\033[31m"
	const ansiGreen = "\033[32m"
	const ansiDim = "\033[2m"
	const ansiReset = "\033[0m"

	// Top border
	sb.WriteString("  ┌" + label + strings.Repeat("─", padding) + "┐\n")

	// Diff body with context compression
	contextCount := 0
	shownLines := 0

	flushContext := func() {
		if contextCount > 0 {
			sb.WriteString(fmt.Sprintf("  %s│  %s%d unchanged line(s)%s│%s\n",
				ansiDim, ansiReset, contextCount, ansiDim, ansiReset))
			contextCount = 0
		}
	}

	shouldShowContext := false
	for idx := range ops {
		o := ops[idx]
		if o.kind == 0 {
			// Check if there's a change nearby
			nearby := false
			for k := idx - maxContextBefore; k <= idx+maxContextAfter; k++ {
				if k >= 0 && k < len(ops) && ops[k].kind != 0 {
					nearby = true
					break
				}
			}
			if nearby {
				flushContext()
				if shownLines < maxTotalLines {
					sb.WriteString(fmt.Sprintf("  │  %s%s\n", ansiDim, o.line))
					shownLines++
				}
			} else if !shouldShowContext {
				contextCount++
			} else {
				flushContext()
				if shownLines < maxTotalLines {
					sb.WriteString(fmt.Sprintf("  │  %s%s\n", ansiDim, o.line))
					shownLines++
				}
			}
		} else {
			shouldShowContext = true
			flushContext()
			if shownLines < maxTotalLines {
				prefix := " "
				color := ansiReset
				if o.kind == 1 {
					prefix = ansiRed + "-"
					color = ansiRed
				} else if o.kind == 2 {
					prefix = ansiGreen + "+"
					color = ansiGreen
				}
				sb.WriteString(fmt.Sprintf("  │%s%s %s%s\n", prefix, color, o.line, ansiReset))
				shownLines++
			}
		}
	}
	flushContext()

	// Overflow indicator
	if totalChanges > 0 && shownLines >= maxTotalLines {
		remaining := totalChanges + contextCount
		if remaining > shownLines {
			sb.WriteString(fmt.Sprintf("  %s│  … %d more change(s) │%s\n",
				ansiDim, remaining-shownLines, ansiReset))
		}
	}

	// Bottom border
	sb.WriteString("  └" + strings.Repeat("─", boxW) + "┘")

	return sb.String()
}

func toolReadFile(path, startStr, endStr string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "error: " + err.Error()
	}
	if info.Size() > 512*1024 {
		return fmt.Sprintf("file too large (%d bytes) — use start_line/end_line to read a range", info.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "error: " + err.Error()
	}
	if len(data) == 0 {
		return "(empty file)"
	}
	lines := strings.Split(string(data), "\n")
	total := len(lines)

	// Parse optional range.
	start, end := 0, total
	if startStr != "" {
		var v int
		if n, _ := fmt.Sscanf(startStr, "%d", &v); n == 1 && v >= 1 {
			start = v - 1
		}
	}
	if endStr != "" {
		var v int
		if n, _ := fmt.Sscanf(endStr, "%d", &v); n == 1 && v >= 1 {
			end = v
		}
	}
	if start >= total {
		return fmt.Sprintf("error: start_line %d exceeds file length (%d lines)", start+1, total)
	}
	if end > total {
		end = total
	}

	const maxLines = 500
	shown := lines[start:end]
	truncated := false
	if len(shown) > maxLines && endStr == "" {
		shown = shown[:maxLines]
		truncated = true
	}

	var sb strings.Builder
	for i, line := range shown {
		fmt.Fprintf(&sb, "%4d  %s\n", start+i+1, line)
	}
	result := strings.TrimRight(sb.String(), "\n")
	if truncated {
		result += fmt.Sprintf("\n\n… showing lines %d–%d of %d total. Use start_line=%d to continue.",
			start+1, start+maxLines, total, start+maxLines+1)
	}
	return result
}

func toolWriteFile(path, content string) string {
	if err := safePathGuard(path); err != nil {
		return "error: " + err.Error()
	}
	// Read old content (if file exists) for diff computation
	oldContent := ""
	oldExists := false
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		if data, err := os.ReadFile(path); err == nil {
			oldContent = string(data)
			oldExists = true
		}
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "error creating directories: " + err.Error()
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "error writing file: " + err.Error()
	}

	// Compute and append diff
	diff := computeDiff(path, oldContent, content)
	result := fmt.Sprintf("wrote %d bytes to %s", len(content), path)
	if oldExists {
		result = fmt.Sprintf("wrote %d bytes to %s (overwrote %d bytes)", len(content), path, len(oldContent))
	}
	if diff != "" {
		result += "\n" + diff
	}
	return result
}

func toolRunCommand(command string) string {
	if blocked, reason := commandSafetyCheck(command); blocked {
		return "security block: " + reason
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}

	out, err := cmd.CombinedOutput()
	result := strings.TrimSpace(string(out))

	// Cap output to prevent flooding the context window.
	const maxOut = 8000
	if len(result) > maxOut {
		result = result[:maxOut] + fmt.Sprintf("\n… truncated (%d bytes total)", len(out))
	}

	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			msg := "error: command timed out after 3 minutes"
			if result != "" {
				return msg + "\n" + result
			}
			return msg
		}
		if result != "" {
			return "exit error: " + err.Error() + "\n" + result
		}
		return "exit error: " + err.Error()
	}
	if result == "" {
		return "done (no output)"
	}
	return result
}

func toolListDirectory(path string) string {
	entries, err := os.ReadDir(path)
	if err != nil {
		return "error: " + err.Error()
	}
	if len(entries) == 0 {
		return "(empty directory)"
	}
	var sb strings.Builder
	dirs, files := 0, 0
	for _, e := range entries {
		if e.IsDir() {
			dirs++
			sb.WriteString("dir  " + e.Name() + "/\n")
		} else {
			files++
			info, _ := e.Info()
			sz := int64(0)
			if info != nil {
				sz = info.Size()
			}
			sb.WriteString(fmt.Sprintf("file %s  (%d B)\n", e.Name(), sz))
		}
	}
	sb.WriteString(fmt.Sprintf("── %d dir(s), %d file(s)", dirs, files))
	return sb.String()
}

func toolSearchFiles(pattern, directory, ext string) string {
	var matches []string
	_ = filepath.WalkDir(directory, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", ".cache", "dist", "build":
				return filepath.SkipDir
			}
			return nil
		}
		if ext != "" && !strings.HasSuffix(d.Name(), ext) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		// Skip files larger than 1 MB — they're usually generated or binary.
		if info, err := d.Info(); err == nil && info.Size() > 1*1024*1024 {
			return nil
		}
		// Skip binary files: any null byte in the first 512 bytes is a reliable indicator.
		probe := data
		if len(probe) > 512 {
			probe = probe[:512]
		}
		if bytes.IndexByte(probe, 0) >= 0 {
			return nil
		}
		lower := strings.ToLower(pattern)
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(strings.ToLower(line), lower) {
				matches = append(matches, fmt.Sprintf("%s:%d: %s", path, i+1, strings.TrimSpace(line)))
				if len(matches) >= 100 {
					return fmt.Errorf("limit reached")
				}
			}
		}
		return nil
	})
	if len(matches) == 0 {
		return "no matches found"
	}
	return strings.Join(matches, "\n")
}

// ── kanban tools ──────────────────────────────────────────────────────────

func toolKanbanAddComment(taskID, comment string) string {
	if kanbanStore == nil {
		return "error: kanban board not available"
	}
	if taskID == "" {
		return "error: task_id is required"
	}
	if comment == "" {
		return "error: comment is required"
	}
	t, err := kanbanStore.AddComment(taskID, "agent", comment)
	if err != nil {
		return "error: " + err.Error()
	}
	_ = kanbanStore.Flush()
	return fmt.Sprintf("comment added to task [%s] %s", t.ID, t.Title)
}

func toolKanbanAddTask(title, description string) string {
	if kanbanStore == nil {
		return "error: kanban board not available (server not started)"
	}
	if title == "" {
		return "error: title is required"
	}
	task := kanbanStore.AddTask(title, description)
	_ = kanbanStore.Flush()
	return fmt.Sprintf("added task #%s to backlog: %s (Kanban board: http://localhost%s/kanban/)", task.ID, task.Title, kanbanPort)
}

func toolKanbanListTasks(status string) string {
	if kanbanStore == nil {
		return "error: kanban board not available"
	}
	var tasks []*Task
	switch strings.ToLower(status) {
	case "backlog":
		tasks = kanbanStore.ListTasks(statusBacklog)
	case "in_progress":
		tasks = kanbanStore.ListTasks(statusInProgress)
	case "done":
		tasks = kanbanStore.ListTasks(statusDone)
	case "":
		tasks = kanbanStore.ListTasks()
	default:
		return fmt.Sprintf("invalid status filter: %q (use: backlog, in_progress, done, or leave empty)", status)
	}
	if len(tasks) == 0 {
		return "no tasks found"
	}
	var sb strings.Builder
	for _, t := range tasks {
		statusEmoji := "📋"
		if t.Status == statusInProgress {
			statusEmoji = "⚡"
		} else if t.Status == statusDone {
			statusEmoji = "✅"
		}
		sb.WriteString(fmt.Sprintf("  %s [%s] %s — %s\n", statusEmoji, t.ID, t.Title, timeAgo(t.CreatedAt)))
		if t.Description != "" {
			sb.WriteString(fmt.Sprintf("      %s\n", t.Description))
		}
	}
	return sb.String()
}

func toolKanbanMoveTask(taskID, status string) string {
	if kanbanStore == nil {
		return "error: kanban board not available"
	}
	var newStatus StatusKind
	switch strings.ToLower(status) {
	case "backlog":
		newStatus = statusBacklog
	case "in_progress":
		newStatus = statusInProgress
	case "done":
		newStatus = statusDone
	default:
		return fmt.Sprintf("invalid status: %q (use: backlog, in_progress, or done)", status)
	}
	t, err := kanbanStore.MoveTask(taskID, newStatus)
	if err != nil {
		return "error: " + err.Error()
	}
	_ = kanbanStore.Flush()
	return fmt.Sprintf("moved task [%s] %s to %s", t.ID, t.Title, status)
}

// ── activity tracking ─────────────────────────────────────────────────────

func toolSetActivity(activity string) string {
	if activity == "" {
		kanbanActivity = ""
		return "activity cleared"
	}
	kanbanActivity = activity
	return fmt.Sprintf("activity set to: %s", activity)
}

// ── fetch_page tool ────────────────────────────────────────────────────────

func (a *Agent) toolFetchPage(url string) string {
	if url == "" {
		return "error: url parameter is required"
	}
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		url = "https://" + url
	}
	return fetchPageText(url)
}

// copyToClipboard writes text to the system clipboard using the available
// platform command. Returns an error string if no clipboard tool is found.
func copyToClipboard(text string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("cmd", "/c", "clip")
	case "darwin":
		cmd = exec.Command("pbcopy")
	default: // linux / WSL
		switch {
		case commandExists("xclip"):
			cmd = exec.Command("xclip", "-selection", "clipboard")
		case commandExists("xsel"):
			cmd = exec.Command("xsel", "--clipboard", "--input")
		case commandExists("wl-copy"):
			cmd = exec.Command("wl-copy")
		default:
			return fmt.Errorf("no clipboard tool found — install xclip, xsel, or wl-copy")
		}
	}
	cmd.Stdin = strings.NewReader(text)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("clipboard write failed: %w", err)
	}
	return nil
}

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func toolPatchFile(path, oldStr, newStr string) string {
	if path == "" {
		return "error: path is required"
	}
	if oldStr == "" {
		return "error: old_string is required (cannot replace empty string)"
	}
	if err := safePathGuard(path); err != nil {
		return "error: " + err.Error()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "error reading file: " + err.Error()
	}
	content := string(data)
	count := strings.Count(content, oldStr)
	if count == 0 {
		lines := strings.Split(content, "\n")
		preview := make([]string, 0, 8)
		for i, l := range lines {
			if i >= 8 {
				break
			}
			preview = append(preview, fmt.Sprintf("%4d  %s", i+1, l))
		}
		return fmt.Sprintf(
			"error: old_string not found in %s\n"+
				"Verify exact text including whitespace and indentation.\n"+
				"File starts with:\n%s",
			path, strings.Join(preview, "\n"),
		)
	}
	if count > 1 {
		return fmt.Sprintf(
			"error: old_string found %d times in %s — add more surrounding context lines to make it unique",
			count, path,
		)
	}
	newContent := strings.Replace(content, oldStr, newStr, 1)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "error creating directories: " + err.Error()
	}
	if err := os.WriteFile(path, []byte(newContent), 0o644); err != nil {
		return "error writing patched file: " + err.Error()
	}

	// Compute diff of the patched section only
	diff := computeDiff(path, oldStr, newStr)
	result := fmt.Sprintf("patched %s — replaced %d chars with %d chars", path, len(oldStr), len(newStr))
	if diff != "" {
		result += "\n" + diff
	}
	return result
}

func toolAppendFile(path, content string) string {
	if path == "" {
		return "error: path is required"
	}
	if err := safePathGuard(path); err != nil {
		return "error: " + err.Error()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "error creating directories: " + err.Error()
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return "error: " + err.Error()
	}
	defer f.Close()
	n, err := f.WriteString(content)
	if err != nil {
		return "error writing: " + err.Error()
	}
	return fmt.Sprintf("appended %d bytes to %s", n, path)
}

func toolDeleteFile(path string) string {
	if path == "" {
		return "error: path is required"
	}
	if err := safePathGuard(path); err != nil {
		return "error: " + err.Error()
	}
	if err := os.Remove(path); err != nil {
		return "error: " + err.Error()
	}
	return "deleted: " + path
}

func toolMoveFile(src, dst string) string {
	if src == "" || dst == "" {
		return "error: src and dst are required"
	}
	if err := safePathGuard(src); err != nil {
		return "error (src): " + err.Error()
	}
	if err := safePathGuard(dst); err != nil {
		return "error (dst): " + err.Error()
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "error creating destination directory: " + err.Error()
	}
	if err := os.Rename(src, dst); err != nil {
		return "error: " + err.Error()
	}
	return fmt.Sprintf("moved %s → %s", src, dst)
}

func toolGlobFiles(pattern, root string) string {
	if pattern == "" {
		return "error: pattern is required"
	}
	if root == "" {
		root = "."
	}
	skipDirs := map[string]bool{
		".git": true, "node_modules": true, "vendor": true, ".cache": true,
		"dist": true, "build": true, "__pycache__": true, ".next": true,
	}
	var matches []string
	_ = filepath.WalkDir(root, func(fpath string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, fpath)
		rel = filepath.ToSlash(rel)
		if globMatch(pattern, rel) {
			matches = append(matches, fpath)
			if len(matches) >= 500 {
				return filepath.SkipAll
			}
		}
		return nil
	})
	if len(matches) == 0 {
		return "no files found matching: " + pattern
	}
	return strings.Join(matches, "\n")
}

// globMatch returns true if path matches the glob pattern.
// Supports multiple ** segments for recursive directory matching.
func globMatch(pattern, path string) bool {
	return globMatchSegs(
		strings.Split(filepath.ToSlash(pattern), "/"),
		strings.Split(filepath.ToSlash(path), "/"),
	)
}

// globMatchSegs recursively matches pattern segments against path segments.
// Each ** segment can consume zero or more path segments.
func globMatchSegs(pats, segs []string) bool {
	for {
		if len(pats) == 0 {
			return len(segs) == 0
		}
		if pats[0] == "**" {
			pats = pats[1:]
			if len(pats) == 0 {
				return true // ** at end matches everything remaining
			}
			// ** can consume 0, 1, 2, … path segments
			for i := 0; i <= len(segs); i++ {
				if globMatchSegs(pats, segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, _ := filepath.Match(pats[0], segs[0]); !ok {
			return false
		}
		pats, segs = pats[1:], segs[1:]
	}
}

// ── PDF generation tool ─────────────────────────────────────────────────

func toolGeneratePDF(title, content, filename string) string {
	path, err := generatePDF(title, content, filename)
	if err != nil {
		return "error generating PDF: " + err.Error()
	}
	abs, _ := filepath.Abs(path)
	return fmt.Sprintf("PDF generated successfully: %s (%d KB) — title: %q", abs, fileSizeKB(path), title)
}

func fileSizeKB(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size() / 1024
}

// ── http_get tool ────────────────────────────────────────────────────────

func toolHTTPGet(url, method, body, headersJSON string) string {
	if url == "" {
		return "error: url is required"
	}
	if method == "" {
		method = "GET"
	}
	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req, err := http.NewRequest(strings.ToUpper(method), url, bodyReader)
	if err != nil {
		return "error: " + err.Error()
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; tinkerbot/1.0)")
	if body != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if headersJSON != "" {
		var extra map[string]string
		if json.Unmarshal([]byte(headersJSON), &extra) == nil {
			for k, v := range extra {
				req.Header.Set(k, v)
			}
		}
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "error: " + err.Error()
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return "error reading response: " + err.Error()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(respBody))
	}
	return string(respBody)
}

func (a *Agent) searchCodebaseTool(query, topKStr string) string {
	if a.rag == nil {
		return "RAG is not enabled. To enable it, set DATABASE_URL in .env and ensure PostgreSQL is running."
	}
	if query == "" {
		return "error: query is required"
	}
	topK := 6
	if topKStr != "" {
		if v, err := fmt.Sscanf(topKStr, "%d", &topK); err != nil || v != 1 {
			topK = 6
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return a.rag.SearchCodebase(ctx, query, topK)
}
