package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	openai "github.com/sashabaranov/go-openai"
)

// ── MCP cache ───────────────────────────────────────────────────────────────

// mcpCachePath is where we persist loaded MCP tool lists so they survive restarts.
const mcpCacheDir = ".mcp-cache"

type mcpCachedData struct {
	Timestamp  time.Time         `json:"timestamp"`
	ServerHash string            `json:"serverHash"` // sha256 of the merged config
	Servers    []mcpCachedServer `json:"servers"`
	Tools      []openai.Tool     `json:"tools"`
}

type mcpCachedServer struct {
	Name  string `json:"name"`
	Tools int    `json:"tools"`
}

// resolveMCPPath returns the first mcp.json path that exists:
// "mcp.json" in cwd, then "config/mcp.json".
func resolveMCPPath() string {
	for _, p := range []string{"mcp.json", filepath.Join("config", "mcp.json")} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "mcp.json"
}

// mcpConfigHash hashes mcp.json plus any discovered Claude config file so that
// cache invalidation catches changes from either source.
// extraPaths are read and included in the hash (used for Claude plugin files).
func mcpConfigHash(extraPaths ...string) (string, error) {
	h := sha256.New()

	// Hash the resolved mcp.json.
	data, err := os.ReadFile(resolveMCPPath())
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	h.Write(data)

	// Hash any extra config files (e.g. Claude Desktop or Claude Code settings).
	for _, p := range extraPaths {
		extra, err := os.ReadFile(p)
		if err == nil {
			h.Write(extra)
		}
	}

	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// loadMCPCache reads and returns cached MCP data if it is still valid
// (not stale and config unchanged). Returns nil on any miss.
func loadMCPCache() *mcpCachedData {
	path := filepath.Join(mcpCacheDir, "cache.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	var cached mcpCachedData
	if err := json.Unmarshal(data, &cached); err != nil {
		return nil
	}

	// Invalidate if more than 24 hours old.
	if time.Since(cached.Timestamp) > 24*time.Hour {
		return nil
	}

	// Invalidate if config has changed.
	hash, err := mcpConfigHash()
	if err != nil || hash == "" {
		return nil
	}
	if cached.ServerHash != hash {
		return nil
	}

	return &cached
}

// saveMCPCache persists the loaded MCP tool lists so they survive restarts.
// extraPaths are additional config files whose content contributed to the hash.
func saveMCPCache(clients []*MCPClient, tools []openai.Tool, extraPaths ...string) {
	hash, err := mcpConfigHash(extraPaths...)
	if err != nil || hash == "" {
		return
	}

	if err := os.MkdirAll(mcpCacheDir, 0o755); err != nil {
		return
	}

	servers := make([]mcpCachedServer, len(clients))
	for i, c := range clients {
		servers[i] = mcpCachedServer{Name: c.name, Tools: countToolsForServer(tools, c.name)}
	}

	cached := mcpCachedData{
		Timestamp:  time.Now(),
		ServerHash: hash,
		Servers:    servers,
		Tools:      tools,
	}

	data, err := json.MarshalIndent(cached, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(mcpCacheDir, "cache.json"), data, 0o644)
}

// countToolsForServer counts how many tool definitions belong to a given server.
func countToolsForServer(tools []openai.Tool, serverName string) int {
	prefix := serverName + "__"
	count := 0
	for _, t := range tools {
		if t.Function != nil && len(t.Function.Name) > len(prefix) &&
			t.Function.Name[:len(prefix)] == prefix {
			count++
		}
	}
	return count
}

// MCPCacheInfo returns a human-readable summary of what's cached.
func MCPCacheInfo() string {
	cached := loadMCPCache()
	if cached == nil {
		return "no cache"
	}
	cacheAge := time.Since(cached.Timestamp).Round(time.Second)
	cacheAgeStr := fmt.Sprintf("%.0fh %.0fm ago", cacheAge.Hours(), float64(int(cacheAge.Minutes())%60))
	return fmt.Sprintf("%d server(s), %d tool(s) — cached %s",
		len(cached.Servers), len(cached.Tools), cacheAgeStr)
}
