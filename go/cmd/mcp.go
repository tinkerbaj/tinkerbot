package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	openai "github.com/sashabaranov/go-openai"
)

// ── config ─────────────────────────────────────────────────────────────────

// MCPServerConfig describes how to launch one MCP server.
// Type/URL are used by Claude's config for SSE servers; we skip those.
type MCPServerConfig struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	Type    string            `json:"type"` // "stdio" (default) or "sse" (not supported)
	URL     string            `json:"url"`  // set on SSE servers
}

func (c MCPServerConfig) isSSE() bool {
	return strings.EqualFold(c.Type, "sse") || c.URL != ""
}

// MCPConfig is the top-level mcp.json structure.
//
//	claudePlugins: true           — auto-discover Claude's settings file
//	claudePlugins: "/path/to/cfg" — use a specific Claude config file
type MCPConfig struct {
	Servers       map[string]MCPServerConfig `json:"servers"`
	ClaudePlugins json.RawMessage            `json:"claudePlugins"`
	RAG           *RAGConfig                 `json:"rag"`
}

// ── JSON-RPC types ─────────────────────────────────────────────────────────

type jrpcReq struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      int         `json:"id,omitempty"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

type jrpcNotif struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
}

type jrpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// ── client ─────────────────────────────────────────────────────────────────

// MCPClient manages a JSON-RPC 2.0 connection to a single MCP server subprocess
// communicating over stdio with newline-delimited JSON messages.
// When loaded from cache, cmd is nil and the client is a stub — CallTool will
// lazily connect on first use.
type MCPClient struct {
	name   string
	cfg    *MCPServerConfig // stored for lazy reconnect
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	enc    *json.Encoder
	dec    *json.Decoder
	mu     sync.Mutex
	nextID int
}

// NewMCPClient starts the server subprocess and performs the MCP initialization handshake.
func NewMCPClient(name string, cfg MCPServerConfig) (*MCPClient, error) {
	if cfg.isSSE() {
		return nil, fmt.Errorf("SSE/HTTP transport is not supported (only stdio)")
	}

	env := os.Environ()
	for k, v := range cfg.Env {
		if v != "" { // skip empty — lets .env values from os.Environ() take precedence
			env = append(env, k+"="+v)
		}
	}

	cmd := exec.Command(cfg.Command, cfg.Args...)
	cmd.Env = env
	cmd.Stderr = io.Discard // hide server debug noise from the TUI

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %q: %w", cfg.Command, err)
	}

	c := &MCPClient{
		name:  name,
		cfg:   &cfg,
		cmd:   cmd,
		stdin: stdinPipe,
		enc:   json.NewEncoder(stdinPipe),
		dec:   json.NewDecoder(bufio.NewReader(stdoutPipe)),
	}
	if err := c.initialize(); err != nil {
		c.Close()
		return nil, fmt.Errorf("handshake: %w", err)
	}
	return c, nil
}

// newStubClient creates an MCPClient that will lazily connect on first tool call.
// Used when restoring from cache.
func newStubClient(name string, cfg MCPServerConfig) *MCPClient {
	return &MCPClient{name: name, cfg: &cfg}
}

// ensureConnected lazily starts the subprocess if this is a stub client from cache.
func (c *MCPClient) ensureConnected() error {
	if c.cmd != nil {
		return nil // already connected
	}
	client, err := NewMCPClient(c.name, *c.cfg)
	if err != nil {
		return err
	}
	// Transfer the live connection state to this receiver.
	c.cmd = client.cmd
	c.stdin = client.stdin
	c.enc = client.enc
	c.dec = client.dec
	c.nextID = client.nextID
	return nil
}

func (c *MCPClient) initialize() error {
	_, err := c.call("initialize", map[string]interface{}{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]interface{}{},
		"clientInfo":      map[string]interface{}{"name": "deepseek-flash", "version": "1.0.0"},
	})
	if err != nil {
		return err
	}
	return c.enc.Encode(jrpcNotif{JSONRPC: "2.0", Method: "notifications/initialized"})
}

// call sends a JSON-RPC request and blocks until the matching response arrives,
// skipping any server notifications received in between.
func (c *MCPClient) call(method string, params interface{}) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.nextID++
	id := c.nextID
	wantID := strconv.Itoa(id)

	if err := c.enc.Encode(jrpcReq{JSONRPC: "2.0", ID: id, Method: method, Params: params}); err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}

	for {
		var resp jrpcResp
		if err := c.dec.Decode(&resp); err != nil {
			return nil, fmt.Errorf("decode: %w", err)
		}
		// skip notifications (null/missing id) and unrelated responses
		if len(resp.ID) == 0 || string(resp.ID) == "null" || string(resp.ID) != wantID {
			continue
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("RPC %s (code %d): %s", method, resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

// ListToolsAsOpenAI fetches the server's tool list and converts each entry to
// an openai.Tool. Names are prefixed "serverName__toolName" to avoid collisions.
func (c *MCPClient) ListToolsAsOpenAI() ([]openai.Tool, error) {
	raw, err := c.call("tools/list", nil)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("parse tools/list: %w", err)
	}

	tools := make([]openai.Tool, 0, len(resp.Tools))
	for _, t := range resp.Tools {
		var params interface{}
		if len(t.InputSchema) > 0 {
			_ = json.Unmarshal(t.InputSchema, &params)
		}
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		tools = append(tools, openai.Tool{
			Type: openai.ToolTypeFunction,
			Function: &openai.FunctionDefinition{
				Name:        c.name + "__" + t.Name,
				Description: "[" + c.name + "] " + t.Description,
				Parameters:  params,
			},
		})
	}
	return tools, nil
}

// CallTool invokes a tool by its original (un-prefixed) name on this server.
// If the client was restored from cache, it lazily connects first.
func (c *MCPClient) CallTool(toolName string, args map[string]interface{}) (string, error) {
	if err := c.ensureConnected(); err != nil {
		return "", fmt.Errorf("connect %q: %w", c.name, err)
	}
	return c.callTool(toolName, args)
}

func (c *MCPClient) callTool(toolName string, args map[string]interface{}) (string, error) {
	raw, err := c.call("tools/call", map[string]interface{}{
		"name":      toolName,
		"arguments": args,
	})
	if err != nil {
		return "", err
	}

	var resp struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return string(raw), nil
	}

	var parts []string
	for _, item := range resp.Content {
		if item.Type == "text" && item.Text != "" {
			parts = append(parts, item.Text)
		}
	}
	result := strings.Join(parts, "\n")
	if result == "" {
		result = string(raw)
	}
	if resp.IsError {
		result = "error: " + result
	}
	return result, nil
}

func (c *MCPClient) Close() {
	if c.cmd == nil {
		return // stub client from cache, no process to close
	}
	_ = c.stdin.Close()
	done := make(chan struct{})
	go func() { _ = c.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = c.cmd.Process.Kill()
	}
}

// ── Claude plugin discovery ─────────────────────────────────────────────────

// claudeConfigPaths returns the candidate paths for Claude's MCP configuration,
// ordered from most-specific to least-specific.
func claudeConfigPaths() []string {
	home, _ := os.UserHomeDir()

	var paths []string

	// Claude Code: project-level settings (checked first)
	paths = append(paths, filepath.Join(".claude", "settings.json"))

	// Claude Code: user-level settings
	if home != "" {
		paths = append(paths, filepath.Join(home, ".claude", "settings.json"))
		paths = append(paths, filepath.Join(home, ".claude.json"))
	}

	// Claude Desktop: platform-specific
	switch runtime.GOOS {
	case "windows":
		if appdata := os.Getenv("APPDATA"); appdata != "" {
			paths = append(paths, filepath.Join(appdata, "Claude", "claude_desktop_config.json"))
		}
	case "darwin":
		if home != "" {
			paths = append(paths,
				filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json"),
			)
		}
	default: // linux
		if home != "" {
			paths = append(paths,
				filepath.Join(home, ".config", "Claude", "claude_desktop_config.json"),
			)
		}
	}

	return paths
}

// loadClaudeServers reads Claude's MCP server list from the given path (or
// auto-discovers it when path is empty). Local mcp.json servers take precedence,
// so these are only used as a base layer.
func loadClaudeServers(explicitPath string) (map[string]MCPServerConfig, error) {
	var candidates []string
	if explicitPath != "" {
		candidates = []string{explicitPath}
	} else {
		candidates = claudeConfigPaths()
	}

	// Claude config files use "mcpServers" (camelCase), both Claude Code and
	// Claude Desktop use this same key.
	type claudeCfg struct {
		MCPServers map[string]MCPServerConfig `json:"mcpServers"`
	}

	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("read %s: %w", p, err)
		}

		var cfg claudeCfg
		if err := json.Unmarshal(data, &cfg); err != nil || len(cfg.MCPServers) == 0 {
			continue
		}

		fmt.Printf("  Loading Claude plugins from %s (%d server(s))\n", p, len(cfg.MCPServers))
		return cfg.MCPServers, nil
	}

	if explicitPath != "" {
		return nil, fmt.Errorf("no mcpServers found in %s", explicitPath)
	}
	return nil, nil // no Claude config present — not an error
}

// parseClaudePlugins interprets the claudePlugins JSON field.
// Returns (enabled=false, "") when the field is absent or false.
// Returns (enabled=true, "") for true.
// Returns (enabled=true, "/path") for a string value.
func parseClaudePlugins(raw json.RawMessage) (enabled bool, path string) {
	if len(raw) == 0 {
		return false, ""
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return b, ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		return true, s
	}
	return false, ""
}

// ── config loading ──────────────────────────────────────────────────────────

// LoadMCPConfig reads mcp.json, optionally merges in Claude's plugin config,
// then either restores cached tool definitions or starts every stdio server
// and fetches their tool lists (caching the result for 24h).
// Returns (nil, nil, nil) when mcp.json does not exist.
func LoadMCPConfig(path string) ([]*MCPClient, []openai.Tool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}

	var cfg MCPConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, nil, fmt.Errorf("parse %s: %w", path, err)
	}

	// Build the merged server map: Claude's servers are the base layer;
	// local mcp.json entries override any name conflicts.
	merged := make(map[string]MCPServerConfig)

	if enabled, pluginPath := parseClaudePlugins(cfg.ClaudePlugins); enabled {
		claudeServers, err := loadClaudeServers(pluginPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  Warning: claude plugins: %v\n", err)
		}
		for name, srv := range claudeServers {
			merged[name] = srv
		}
	}

	for name, srv := range cfg.Servers {
		merged[name] = srv // local entries win on conflict
	}

	// ── Try cache first ────────────────────────────────────────────────
	if cached := loadMCPCache(); cached != nil {
		cacheAge := time.Since(cached.Timestamp).Round(time.Second)
		fmt.Printf("  ✓ MCP restored from cache (%d server(s), %d tool(s), %.0fh old)\n",
			len(cached.Servers), len(cached.Tools), cacheAge.Hours())
		// Create lightweight stub clients that will connect lazily on first use.
		var clients []*MCPClient
		for _, s := range cached.Servers {
			cfg, ok := merged[s.Name]
			if !ok || cfg.isSSE() {
				continue
			}
			clients = append(clients, newStubClient(s.Name, cfg))
		}
		return clients, cached.Tools, nil
	}

	// ── No cache: connect fresh ─────────────────────────────────────────
	var clients []*MCPClient
	var allTools []openai.Tool

	for name, srv := range merged {
		if srv.isSSE() {
			fmt.Printf("  — MCP %q skipped (SSE/HTTP transport not supported)\n", name)
			continue
		}
		client, err := NewMCPClient(name, srv)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  ✗ MCP %q: %v\n", name, err)
			continue
		}
		tools, err := client.ListToolsAsOpenAI()
		if err != nil {
			fmt.Fprintf(os.Stderr, "  ✗ MCP %q list tools: %v\n", name, err)
			client.Close()
			continue
		}
		fmt.Printf("  ✓ MCP %q: %d tool(s)\n", name, len(tools))
		clients = append(clients, client)
		allTools = append(allTools, tools...)
	}

	// Save cache for next launch.
	if len(clients) > 0 {
		saveMCPCache(clients, allTools)
	}

	return clients, allTools, nil
}
