package main

import (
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
		makeTool("read_file", "Read a file's contents", schema(
			props{"path": strParam("File path to read")},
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
		makeTool("http_get", "Make an HTTP GET request to any URL and return the response body. Use for public REST APIs (Binance, DeFiLlama, GitHub, etc.) that return JSON or plain text — NOT for rendered web pages.", schema(
			props{"url": strParam("Full URL including query parameters")},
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
		return toolReadFile(p["path"])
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
		return toolHTTPGet(p["url"])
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
	case "glob_files":
		return toolGlobFiles(p["pattern"], p["root"])
	case "search_codebase":
		return a.searchCodebaseTool(p["query"], p["top_k"])
	default:
		return "unknown tool: " + name
	}
}

// ── implementations ────────────────────────────────────────────────────────

func toolReadFile(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "error: " + err.Error()
	}
	if info.Size() > 512*1024 {
		return fmt.Sprintf("file too large (%d bytes) — refusing to read entire file", info.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "error: " + err.Error()
	}
	if len(data) == 0 {
		return "(empty file)"
	}
	lines := strings.Split(string(data), "\n")
	var sb strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&sb, "%4d  %s\n", i+1, line)
	}
	return strings.TrimRight(sb.String(), "\n")
}

func toolWriteFile(path, content string) string {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "error creating directories: " + err.Error()
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "error writing file: " + err.Error()
	}
	return fmt.Sprintf("wrote %d bytes to %s", len(content), path)
}

func toolRunCommand(command string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}

	out, err := cmd.CombinedOutput()
	result := strings.TrimSpace(string(out))
	if err != nil {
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
	var sb strings.Builder
	for _, e := range entries {
		if e.IsDir() {
			sb.WriteString("dir  " + e.Name() + "/\n")
		} else {
			info, _ := e.Info()
			sz := int64(0)
			if info != nil {
				sz = info.Size()
			}
			sb.WriteString(fmt.Sprintf("file %s  (%d B)\n", e.Name(), sz))
		}
	}
	result := strings.TrimSpace(sb.String())
	if result == "" {
		return "(empty directory)"
	}
	return result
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
		lower := strings.ToLower(pattern)
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(strings.ToLower(line), lower) {
				matches = append(matches, fmt.Sprintf("%s:%d: %s", path, i+1, strings.TrimSpace(line)))
				if len(matches) >= 50 {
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
	return fmt.Sprintf("patched %s — replaced %d chars with %d chars", path, len(oldStr), len(newStr))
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
// Supports ** for recursive directory matching.
func globMatch(pattern, path string) bool {
	pattern = filepath.ToSlash(pattern)
	path = filepath.ToSlash(path)
	if !strings.Contains(pattern, "**") {
		matched, _ := filepath.Match(filepath.FromSlash(pattern), filepath.FromSlash(path))
		return matched
	}
	// Split on **/ and try to match prefix + any-depth + suffix
	idx := strings.Index(pattern, "**/")
	prefix := pattern[:idx]
	suffix := pattern[idx+3:]
	// Check prefix
	if prefix != "" && !strings.HasPrefix(path, prefix) {
		return false
	}
	remaining := path
	if prefix != "" {
		remaining = strings.TrimPrefix(path[len(prefix):], "/")
	}
	// Try matching the suffix against each trailing subpath
	parts := strings.Split(remaining, "/")
	for i := range parts {
		sub := strings.Join(parts[i:], "/")
		if matched, _ := filepath.Match(filepath.FromSlash(suffix), filepath.FromSlash(sub)); matched {
			return true
		}
	}
	return false
}

func toolHTTPGet(url string) string {
	if url == "" {
		return "error: url is required"
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return "error: " + err.Error()
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return "error reading response: " + err.Error()
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return string(body)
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
