package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ── web_search ─────────────────────────────────────────────────────────────

func toolWebSearch(query, numResultsStr string) string {
	if query == "" {
		return "error: query is required"
	}
	apiKey := os.Getenv("BRAVE_API_KEY")
	if apiKey == "" {
		return "error: BRAVE_API_KEY not set — add it to config/.env"
	}
	n := 5
	if numResultsStr != "" {
		fmt.Sscanf(numResultsStr, "%d", &n)
	}
	if n < 1 {
		n = 1
	}
	if n > 10 {
		n = 10
	}

	endpoint := fmt.Sprintf("https://api.search.brave.com/res/v1/web/search?q=%s&count=%d",
		url.QueryEscape(query), n)
	req, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		return "error: " + err.Error()
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", apiKey)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "error: " + err.Error()
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode != 200 {
		return fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
				Age         string `json:"age"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "error parsing response: " + err.Error()
	}
	if len(result.Web.Results) == 0 {
		return "no results found"
	}

	var sb strings.Builder
	for i, r := range result.Web.Results {
		sb.WriteString(fmt.Sprintf("%d. %s\n   %s\n", i+1, r.Title, r.URL))
		if r.Description != "" {
			sb.WriteString(fmt.Sprintf("   %s\n", r.Description))
		}
		if r.Age != "" {
			sb.WriteString(fmt.Sprintf("   (%s)\n", r.Age))
		}
		sb.WriteString("\n")
	}
	return strings.TrimSpace(sb.String())
}

// ── download_file ──────────────────────────────────────────────────────────

func toolDownloadFile(rawURL, destPath string) string {
	if rawURL == "" {
		return "error: url is required"
	}
	if destPath == "" {
		// Use filename from URL.
		parsed, err := url.Parse(rawURL)
		if err != nil {
			return "error: " + err.Error()
		}
		destPath = filepath.Base(parsed.Path)
		if destPath == "" || destPath == "." {
			destPath = "download"
		}
	}
	if err := safePathGuard(destPath); err != nil {
		return "error: " + err.Error()
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "error creating directory: " + err.Error()
	}

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(rawURL)
	if err != nil {
		return "error: " + err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Sprintf("HTTP %d from %s", resp.StatusCode, rawURL)
	}

	f, err := os.Create(destPath)
	if err != nil {
		return "error creating file: " + err.Error()
	}
	defer f.Close()

	n, err := io.Copy(f, resp.Body)
	if err != nil {
		return "error writing file: " + err.Error()
	}
	return fmt.Sprintf("downloaded %d bytes → %s", n, destPath)
}

// ── json_query ─────────────────────────────────────────────────────────────

func toolJSONQuery(jsonStr, path string) string {
	if jsonStr == "" {
		return "error: json_string is required"
	}
	var data interface{}
	if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
		return "error parsing JSON: " + err.Error()
	}
	path = strings.TrimSpace(path)
	if path == "" || path == "." {
		b, _ := json.MarshalIndent(data, "", "  ")
		return string(b)
	}
	result, err := jsonEval(data, path)
	if err != nil {
		return "error: " + err.Error()
	}
	switch v := result.(type) {
	case string:
		return v
	default:
		b, _ := json.MarshalIndent(result, "", "  ")
		return string(b)
	}
}

func jsonEval(data interface{}, expr string) (interface{}, error) {
	// Handle pipe: ". | operator"
	if idx := strings.Index(expr, " | "); idx >= 0 {
		left := strings.TrimSpace(expr[:idx])
		op := strings.TrimSpace(expr[idx+3:])
		val, err := jsonEval(data, left)
		if err != nil {
			return nil, err
		}
		switch op {
		case "length":
			switch v := val.(type) {
			case []interface{}:
				return float64(len(v)), nil
			case map[string]interface{}:
				return float64(len(v)), nil
			case string:
				return float64(len(v)), nil
			}
			return nil, fmt.Errorf("length not supported for %T", val)
		case "keys":
			m, ok := val.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("keys requires object")
			}
			keys := make([]interface{}, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Slice(keys, func(i, j int) bool {
				return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j])
			})
			return keys, nil
		case "values":
			m, ok := val.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("values requires object")
			}
			out := make([]interface{}, 0, len(m))
			for _, v := range m {
				out = append(out, v)
			}
			return out, nil
		case "first":
			a, ok := val.([]interface{})
			if !ok || len(a) == 0 {
				return nil, fmt.Errorf("first requires non-empty array")
			}
			return a[0], nil
		case "last":
			a, ok := val.([]interface{})
			if !ok || len(a) == 0 {
				return nil, fmt.Errorf("last requires non-empty array")
			}
			return a[len(a)-1], nil
		default:
			return nil, fmt.Errorf("unknown operator: %s", op)
		}
	}

	if expr == "." {
		return data, nil
	}

	// Navigate dot-separated path with optional array indexing.
	current := data
	for _, part := range splitJSONPath(strings.TrimPrefix(expr, ".")) {
		if part == "" {
			continue
		}
		// Check for array index: name[N] or [N]
		if bOpen := strings.Index(part, "["); bOpen >= 0 {
			name := part[:bOpen]
			idxStr := strings.Trim(part[bOpen:], "[]")
			if name != "" {
				m, ok := current.(map[string]interface{})
				if !ok {
					return nil, fmt.Errorf("expected object for %q, got %T", name, current)
				}
				v, ok := m[name]
				if !ok {
					return nil, fmt.Errorf("field %q not found", name)
				}
				current = v
			}
			arr, ok := current.([]interface{})
			if !ok {
				return nil, fmt.Errorf("expected array for [%s], got %T", idxStr, current)
			}
			n := 0
			if _, err := fmt.Sscanf(idxStr, "%d", &n); err != nil {
				return nil, fmt.Errorf("invalid index: %s", idxStr)
			}
			if n < 0 {
				n = len(arr) + n
			}
			if n < 0 || n >= len(arr) {
				return nil, fmt.Errorf("index %d out of range (len %d)", n, len(arr))
			}
			current = arr[n]
		} else {
			m, ok := current.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("expected object for %q, got %T", part, current)
			}
			v, ok := m[part]
			if !ok {
				return nil, fmt.Errorf("field %q not found", part)
			}
			current = v
		}
	}
	return current, nil
}

func splitJSONPath(path string) []string {
	var parts []string
	var cur strings.Builder
	depth := 0
	for _, r := range path {
		switch r {
		case '[':
			depth++
			cur.WriteRune(r)
		case ']':
			depth--
			cur.WriteRune(r)
		case '.':
			if depth == 0 {
				if cur.Len() > 0 {
					parts = append(parts, cur.String())
					cur.Reset()
				}
			} else {
				cur.WriteRune(r)
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}
