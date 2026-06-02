package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	openai "github.com/sashabaranov/go-openai"
)

// systemPrompt is superseded by AgentProfile.Prompt — kept for reference only.
const systemPrompt = ""

type Agent struct {
	client         *openai.Client
	messages       []openai.ChatCompletionMessage
	mcpClients     []*MCPClient
	mcpTools       []openai.Tool
	rag            *RAGIndex
	shellCtx       string
	currentProfile *AgentProfile
	model          string
	showThinking   bool
	thinkingEffort string // "low", "medium", "high" — empty means off
	headless       bool   // true = silent CloakBrowser, false = visible window

	// ragContext holds context retrieved for the current turn.
	// It is injected into the API request messages but NOT stored in history.
	ragContext string

	// changeLog accumulates files written this session so the model never
	// reverts them. Injected into every API call alongside ragContext.
	changeLog []string
}

func (a *Agent) SetModel(model string)      { a.model = model }
func (a *Agent) SetThinking(show bool)      { a.showThinking = show }
func (a *Agent) SetThinkingEffort(e string) { a.thinkingEffort = e }
func (a *Agent) SetHeadless(h bool)         { a.headless = h }

// reindexFile immediately re-embeds only the changed chunks of a written file
// so the RAG never serves stale content for it again.
func (a *Agent) reindexFile(path string) {
	if a.rag == nil {
		return
	}
	h, err := fileContentHash(path)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	a.rag.indexFile(ctx, path, h) //nolint:errcheck
}

// logChange records a file modification so it is visible in every subsequent
// API call, preventing the model from treating RAG-retrieved old content as
// the truth.
func (a *Agent) logChange(path string) {
	entry := "modified " + path
	for _, e := range a.changeLog {
		if e == entry {
			return // already logged
		}
	}
	const maxChangeLog = 50
	if len(a.changeLog) >= maxChangeLog {
		a.changeLog = a.changeLog[1:] // drop oldest
	}
	a.changeLog = append(a.changeLog, entry)
}

func NewAgent(apiKey string, mcpClients []*MCPClient, mcpTools []openai.Tool, rag *RAGIndex, shellCtx string) *Agent {
	cfg := openai.DefaultConfig(apiKey)
	baseURL := os.Getenv("API_BASE_URL")
	if baseURL == "" {
		baseURL = "https://api.deepseek.com/v1"
	}
	cfg.BaseURL = baseURL
	defaultModel := os.Getenv("API_MODEL")
	if defaultModel == "" {
		defaultModel = "deepseek-v4-flash"
	}
	a := &Agent{
		client:         openai.NewClientWithConfig(cfg),
		mcpClients:     mcpClients,
		mcpTools:       mcpTools,
		rag:            rag,
		shellCtx:       shellCtx,
		currentProfile: profileDefault,
		model:          defaultModel,
		headless:       true,
	}
	a.resetMessages(profileDefault)
	return a
}

// SwitchProfile resets the conversation with the new agent's system prompt.
func (a *Agent) SwitchProfile(p *AgentProfile) {
	a.currentProfile = p
	a.resetMessages(p)
	a.ragContext = ""
	a.changeLog = nil
}

// trimHistory caps message history to prevent context overflow on long sessions.
// Keeps the system message + most recent messages, snapping the cut to the start
// of a user message so we never orphan a tool-call/tool-result pair.
func (a *Agent) trimHistory() {
	const maxMsgs = 80
	if len(a.messages) <= maxMsgs {
		return
	}
	system := a.messages[0]
	// Aim to keep ~60 messages; scan forward from that point until we land on
	// a user message so that tool-call groups are never split across the boundary.
	start := len(a.messages) - 60
	if start < 1 {
		start = 1
	}
	for start < len(a.messages) && a.messages[start].Role != openai.ChatMessageRoleUser {
		start++
	}
	if start >= len(a.messages) {
		// Fallback: all remaining are non-user; hard-trim.
		start = len(a.messages) - 60
		if start < 1 {
			start = 1
		}
	}
	a.messages = append([]openai.ChatCompletionMessage{system}, a.messages[start:]...)
}

// UpdateShellContext replaces the shell context and rebuilds the system message
// without clearing conversation history.
func (a *Agent) UpdateShellContext(shellCtx string) {
	a.shellCtx = shellCtx
	if len(a.messages) > 0 && a.messages[0].Role == openai.ChatMessageRoleSystem {
		a.messages[0].Content = a.currentProfile.Prompt + shellCtx
	}
}

func (a *Agent) resetMessages(p *AgentProfile) {
	a.messages = []openai.ChatCompletionMessage{
		{Role: openai.ChatMessageRoleSystem, Content: p.Prompt + a.shellCtx + loadProjectContext() + a.buildMCPContext() + a.buildMemoryContext()},
	}
}

// buildMemoryContext generates the system-prompt section from stored lessons and feedback.
func (a *Agent) buildMemoryContext() string {
	lessons := LoadRecentLessons(40)
	feedback := LoadRecentFeedback(20)
	return FormatMemoryContext(lessons, feedback)
}

// RunReflection calls the API to extract lessons from the current conversation.
// Returns extracted lessons without modifying any state — caller decides what to save.
func (a *Agent) RunReflection(ctx context.Context) ([]Lesson, error) {
	if len(a.messages) < 5 {
		return nil, fmt.Errorf("not enough conversation history (need at least 2 full exchanges)")
	}

	const reflectPrompt = `Review our conversation and extract lessons for future sessions.

Output ONLY valid JSON — no markdown fences, no explanation, nothing else:
{
  "lessons": [
    {"type": "preference", "content": "..."},
    {"type": "mistake",    "content": "..."},
    {"type": "pattern",    "content": "..."},
    {"type": "fact",       "content": "..."}
  ]
}

Types:
  preference — how this user likes to communicate, format responses, or work
  mistake    — an error you made that was corrected; phrase as a rule to avoid repeating it
  pattern    — an approach or tool use that worked particularly well this session
  fact       — a project/domain fact worth knowing in future sessions

Rules:
  • Be specific and actionable — vague entries like "be helpful" are useless
  • 3–8 lessons total; omit obvious things
  • If nothing meaningful happened, output {"lessons":[]}`

	msgs := make([]openai.ChatCompletionMessage, len(a.messages))
	copy(msgs, a.messages)
	msgs = append(msgs, openai.ChatCompletionMessage{
		Role:    openai.ChatMessageRoleUser,
		Content: reflectPrompt,
	})

	resp, err := a.client.CreateChatCompletion(ctx, openai.ChatCompletionRequest{
		Model:    a.model,
		Messages: msgs,
	})
	if err != nil {
		return nil, fmt.Errorf("reflection API call: %w", err)
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("empty response from API")
	}

	raw := resp.Choices[0].Message.Content
	// Extract JSON robustly — tolerate any surrounding text or markdown fences.
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end < start {
		return nil, fmt.Errorf("no JSON object found in reflection response")
	}
	raw = raw[start : end+1]

	var result struct {
		Lessons []struct {
			Type    string `json:"type"`
			Content string `json:"content"`
		} `json:"lessons"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return nil, fmt.Errorf("parse reflection JSON: %w", err)
	}

	agentName := profileDefault.Name
	if a.currentProfile != nil {
		agentName = a.currentProfile.Name
	}

	var lessons []Lesson
	for _, l := range result.Lessons {
		if strings.TrimSpace(l.Content) == "" {
			continue
		}
		lessons = append(lessons, Lesson{
			Timestamp: time.Now(),
			Type:      l.Type,
			Content:   l.Content,
			Agent:     agentName,
		})
	}
	return lessons, nil
}

// buildMCPContext returns a compact system-prompt section naming MCP servers and
// their tools. Full schemas are already sent in every API request via the tools
// parameter, so descriptions are omitted here to save tokens.
func (a *Agent) buildMCPContext() string {
	if len(a.mcpTools) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("\n\n━━━ MCP TOOLS AVAILABLE ━━━\n")
	sb.WriteString("Use these proactively — full schemas are in your tools list.\n\n")

	servers := map[string][]string{}
	var order []string
	for _, t := range a.mcpTools {
		fn := t.Function
		idx := strings.Index(fn.Name, "__")
		if idx < 0 {
			continue
		}
		srv := fn.Name[:idx]
		tool := fn.Name[idx+2:]
		if _, seen := servers[srv]; !seen {
			order = append(order, srv)
		}
		servers[srv] = append(servers[srv], tool)
	}
	for _, srv := range order {
		sb.WriteString("  [" + srv + "]  " + strings.Join(servers[srv], ", ") + "\n")
	}
	sb.WriteString("━━━ END MCP TOOLS ━━━")
	return sb.String()
}

// projectCtx caches the result of loadProjectContext so file I/O only happens
// once per process. The files don't change during a session.
var projectCtxOnce sync.Once
var projectCtxCached string

// loadProjectContext reads AGENTS.md, CLAUDE.md, and README.md from the
// current directory and up to two parent directories, injecting their content
// into the system prompt so the agent always has project context from turn one.
func loadProjectContext() string {
	projectCtxOnce.Do(func() { projectCtxCached = computeProjectContext() })
	return projectCtxCached
}

func computeProjectContext() string {
	candidates := []string{"AGENTS.md", "CLAUDE.md", "README.md"}

	// Search cwd, parent, and grandparent — mirrors how Claude Code finds CLAUDE.md.
	searchDirs := []string{"."}
	if abs, err := filepath.Abs("."); err == nil {
		p1 := filepath.Dir(abs)
		p2 := filepath.Dir(p1)
		if p1 != abs {
			searchDirs = append(searchDirs, p1)
		}
		if p2 != p1 {
			searchDirs = append(searchDirs, p2)
		}
	}

	seen := map[string]bool{}
	var sections []string

	for _, dir := range searchDirs {
		for _, name := range candidates {
			path := filepath.Join(dir, name)
			abs, err := filepath.Abs(path)
			if err != nil || seen[abs] {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil || len(strings.TrimSpace(string(data))) == 0 {
				continue
			}
			seen[abs] = true
			rel, _ := filepath.Rel(".", path)
			sections = append(sections, fmt.Sprintf("### %s\n%s", rel, string(data)))
		}
	}

	if len(sections) == 0 {
		return ""
	}

	return "\n\n━━━ PROJECT CONTEXT (authoritative — read before acting) ━━━\n\n" +
		strings.Join(sections, "\n\n") +
		"\n\n━━━ END PROJECT CONTEXT ━━━"
}

func (a *Agent) allTools() []openai.Tool {
	result := getTools()
	for _, t := range a.mcpTools {
		if t.Function != nil && t.Function.Parameters != nil {
			cleaned := openai.Tool{
				Type: t.Type,
				Function: &openai.FunctionDefinition{
					Name:        t.Function.Name,
					Description: t.Function.Description,
					Parameters:  sanitizeSchemaParams(t.Function.Parameters),
				},
			}
			result = append(result, cleaned)
		} else {
			result = append(result, t)
		}
	}
	return result
}

// sanitizeSchemaParams recursively strips JSON Schema meta-fields that
// DeepSeek's API does not support and that cause 400 deserialization errors.
// Specifically removes: $schema (meta-schema declaration) and
// additionalProperties (not supported in DeepSeek tool schemas).
func sanitizeSchemaParams(params any) any {
	switch v := params.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(v))
		for k, val := range v {
			if k == "$schema" || k == "additionalProperties" {
				continue
			}
			out[k] = sanitizeSchemaParams(val)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, item := range v {
			out[i] = sanitizeSchemaParams(item)
		}
		return out
	default:
		return params
	}
}

// ChatStream runs one full agent turn in a goroutine, sending progress events to ch.
// Always terminates with EvDone or EvError. ctx can be cancelled to interrupt early.
func (a *Agent) ChatStream(ctx context.Context, userInput string, ch chan<- StreamEvent) {
	a.messages = append(a.messages, openai.ChatCompletionMessage{
		Role:    openai.ChatMessageRoleUser,
		Content: userInput,
	})

	// RAG: retrieve relevant context and inject it into the first API call.
	if a.rag != nil {
		ragCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		chunks, err := a.rag.Query(ragCtx, userInput, 0)
		cancel()
		if err == nil && len(chunks) > 0 {
			a.ragContext = FormatContext(chunks)
			ch <- StreamEvent{
				Type:    EvRAGContext,
				Content: fmt.Sprintf("retrieved %d chunks from %d file(s)", len(chunks), UniqueFiles(chunks)),
			}
		}
	}

	// Trim conversation history when it grows very long to prevent context overflow.
	a.trimHistory()

	var totalUsage openai.Usage
	for {
		select {
		case <-ctx.Done():
			ch <- StreamEvent{Type: EvDone, Usage: &totalUsage}
			return
		default:
		}

		content, toolCalls, usage, err := a.streamOnce(ctx, ch)
		if usage != nil {
			totalUsage.PromptTokens += usage.PromptTokens
			totalUsage.CompletionTokens += usage.CompletionTokens
			totalUsage.TotalTokens += usage.TotalTokens
		}
		if err != nil {
			if ctx.Err() != nil {
				ch <- StreamEvent{Type: EvDone, Usage: &totalUsage}
			} else {
				ch <- StreamEvent{Type: EvError, Err: err}
			}
			return
		}

		assistantMsg := openai.ChatCompletionMessage{
			Role:    openai.ChatMessageRoleAssistant,
			Content: content,
		}
		if len(toolCalls) > 0 {
			assistantMsg.ToolCalls = toolCalls
		}
		a.messages = append(a.messages, assistantMsg)

		if len(toolCalls) == 0 {
			break
		}

		for _, tc := range toolCalls {
			select {
			case <-ctx.Done():
				ch <- StreamEvent{Type: EvDone, Usage: &totalUsage}
				return
			default:
			}

			preview := tc.Function.Name + "(" + argPreview(tc.Function.Arguments) + ")"
			ch <- StreamEvent{Type: EvToolCall, Content: preview}

			result := a.dispatchTool(tc.Function.Name, tc.Function.Arguments)
			ch <- StreamEvent{Type: EvToolResult, Content: result}

			a.messages = append(a.messages, openai.ChatCompletionMessage{
				Role:       openai.ChatMessageRoleTool,
				Content:    result,
				ToolCallID: tc.ID,
			})
		}
	}

	ch <- StreamEvent{Type: EvDone, Usage: &totalUsage}
}

// dispatchTool routes to either a built-in tool or an MCP server tool.
// MCP tool names have the form "serverName__toolName".
func (a *Agent) dispatchTool(name, args string) string {
	if idx := strings.Index(name, "__"); idx >= 0 {
		serverName := name[:idx]
		toolName := name[idx+2:]
		return a.callMCPTool(serverName, toolName, args)
	}
	result := a.dispatchBuiltinTool(name, args)

	// After a successful write_file: re-index the file in RAG so the vector DB
	// never serves the old version again, and record the change so the model
	// always knows not to revert it.
	if (name == "write_file" || name == "patch_file") && !strings.HasPrefix(result, "error") {
		var p map[string]string
		if json.Unmarshal([]byte(args), &p) == nil && p["path"] != "" {
			a.reindexFile(p["path"])
			a.logChange(p["path"])
		}
	}

	return result
}

func (a *Agent) callMCPTool(serverName, toolName, argsJSON string) string {
	var args map[string]interface{}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "error parsing args: " + err.Error()
	}
	for _, c := range a.mcpClients {
		if c.name == serverName {
			result, err := c.CallTool(toolName, args)
			if err != nil {
				return "error: " + err.Error()
			}
			return result
		}
	}
	return "MCP server not found: " + serverName
}

// streamOnce makes one streaming API call.
// If ragContext is set it is prepended to the last user message for this call only
// (not stored in history), then cleared.
// estimateTokens returns a rough token count using the 4-chars-per-token rule.
func estimateTokens(s string) int {
	return (len(s) + 3) / 4
}

func (a *Agent) streamOnce(ctx context.Context, ch chan<- StreamEvent) (string, []openai.ToolCall, *openai.Usage, error) {
	messages := a.messages
	if a.ragContext != "" || len(a.changeLog) > 0 {
		messages = make([]openai.ChatCompletionMessage, len(a.messages))
		copy(messages, a.messages)
		last := len(messages) - 1
		if messages[last].Role == openai.ChatMessageRoleUser {
			var prefix string
			if len(a.changeLog) > 0 {
				prefix = "FILES MODIFIED THIS SESSION (authoritative — do not revert):\n"
				for _, e := range a.changeLog {
					prefix += "• " + e + "\n"
				}
				prefix += "\n"
			}
			if a.ragContext != "" {
				prefix += a.ragContext + "\n\n"
			}
			messages[last].Content = prefix + messages[last].Content
		}
		a.ragContext = ""
	}

	// DeepSeek requires `content` to be present on every message. go-openai uses
	// omitempty, so empty strings are dropped from the JSON entirely and DeepSeek
	// returns 400 "missing field content". Fix two known sources:
	//   - Assistant messages that only contain tool_calls (no text content)
	//   - Tool result messages from tools that returned empty output
	//     (e.g. list_directory on an empty dir, read_file on an empty file)
	// We mutate the slice in place — when messages == a.messages (no RAG copy)
	// this also updates history, which is harmless since " " is not meaningful.
	for i := range messages {
		if messages[i].Content == "" && len(messages[i].MultiContent) == 0 {
			switch messages[i].Role {
			case openai.ChatMessageRoleAssistant, openai.ChatMessageRoleTool:
				messages[i].Content = " "
			}
		}
	}

	req := openai.ChatCompletionRequest{
		Model:    a.model,
		Messages: messages,
		Tools:    a.allTools(),
		StreamOptions: &openai.StreamOptions{
			IncludeUsage: true,
		},
	}
	if a.showThinking && a.thinkingEffort != "" {
		req.ReasoningEffort = a.thinkingEffort
	}
	stream, err := a.client.CreateChatCompletionStream(ctx, req)
	if err != nil {
		return "", nil, nil, fmt.Errorf("create stream: %w", err)
	}
	defer stream.Close()

	var content strings.Builder
	acc := map[int]*openai.ToolCall{}
	var lastUsage *openai.Usage

	for {
		chunk, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, nil, fmt.Errorf("stream recv: %w", err)
		}
		if chunk.Usage != nil {
			lastUsage = chunk.Usage
		}
		if len(chunk.Choices) == 0 {
			continue
		}

		delta := chunk.Choices[0].Delta

		if delta.ReasoningContent != "" && a.showThinking {
			ch <- StreamEvent{Type: EvThinking, Content: delta.ReasoningContent}
		}

		if delta.Content != "" {
			ch <- StreamEvent{Type: EvChunk, Content: delta.Content}
			content.WriteString(delta.Content)
		}

		for _, tc := range delta.ToolCalls {
			if tc.Index == nil {
				continue
			}
			i := *tc.Index
			if _, ok := acc[i]; !ok {
				acc[i] = &openai.ToolCall{Index: tc.Index, Type: openai.ToolTypeFunction}
			}
			if tc.ID != "" {
				acc[i].ID = tc.ID
			}
			if tc.Function.Name != "" {
				acc[i].Function.Name = tc.Function.Name
			}
			acc[i].Function.Arguments += tc.Function.Arguments
		}
	}

	toolCalls := make([]openai.ToolCall, len(acc))
	for i, tc := range acc {
		toolCalls[i] = *tc
	}

	// Fallback: if the API didn't return usage (DeepSeek streaming sometimes omits it),
	// estimate from the content that was actually sent and received.
	if lastUsage == nil || (lastUsage.PromptTokens == 0 && lastUsage.CompletionTokens == 0) {
		promptToks := 0
		for _, m := range messages {
			promptToks += estimateTokens(m.Content)
			for _, tc := range m.ToolCalls {
				promptToks += estimateTokens(tc.Function.Arguments)
			}
		}
		lastUsage = &openai.Usage{
			PromptTokens:     promptToks,
			CompletionTokens: estimateTokens(content.String()),
			TotalTokens:      promptToks + estimateTokens(content.String()),
		}
	}

	return content.String(), toolCalls, lastUsage, nil
}

func argPreview(args string) string {
	args = strings.TrimSpace(args)
	if len(args) > 60 {
		return args[:57] + "..."
	}
	return args
}
