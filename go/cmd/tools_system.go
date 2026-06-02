package main

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// ── get_env / list_env ─────────────────────────────────────────────────────

func toolGetEnv(key string) string {
	if key == "" {
		return "error: key is required"
	}
	val := os.Getenv(key)
	if val == "" {
		return fmt.Sprintf("%s is not set", key)
	}
	return fmt.Sprintf("%s=%s", key, val)
}

func toolListEnv(prefix string) string {
	env := os.Environ()
	var sb strings.Builder
	count := 0
	for _, e := range env {
		if prefix == "" || strings.HasPrefix(strings.ToUpper(e), strings.ToUpper(prefix)) {
			sb.WriteString(e + "\n")
			count++
		}
	}
	if count == 0 {
		if prefix != "" {
			return fmt.Sprintf("no env vars matching prefix %q", prefix)
		}
		return "no env vars found"
	}
	return strings.TrimSpace(sb.String())
}

// ── clipboard_read ─────────────────────────────────────────────────────────

func toolClipboardRead() string {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("powershell", "-NoProfile", "-Command", "Get-Clipboard")
	case "darwin":
		cmd = exec.Command("pbpaste")
	default:
		switch {
		case commandExists("xclip"):
			cmd = exec.Command("xclip", "-selection", "clipboard", "-o")
		case commandExists("xsel"):
			cmd = exec.Command("xsel", "--clipboard", "--output")
		case commandExists("wl-paste"):
			cmd = exec.Command("wl-paste")
		default:
			// WSL fallback
			cmd = exec.Command("powershell.exe", "-NoProfile", "-Command", "Get-Clipboard")
		}
	}
	out, err := cmd.Output()
	if err != nil {
		return "error reading clipboard: " + err.Error()
	}
	text := strings.TrimRight(string(out), "\r\n")
	if text == "" {
		return "(clipboard is empty)"
	}
	return text
}

// ── tcp_check ──────────────────────────────────────────────────────────────

func toolTCPCheck(host, port, timeoutStr string) string {
	if host == "" || port == "" {
		return "error: host and port are required"
	}
	timeout := 3 * time.Second
	if timeoutStr != "" {
		var secs float64
		if _, err := fmt.Sscanf(timeoutStr, "%f", &secs); err == nil && secs > 0 {
			timeout = time.Duration(secs*1000) * time.Millisecond
		}
	}
	addr := net.JoinHostPort(host, port)
	start := time.Now()
	conn, err := net.DialTimeout("tcp", addr, timeout)
	elapsed := time.Since(start).Round(time.Millisecond)
	if err != nil {
		return fmt.Sprintf("✗ %s unreachable (%v, %s)", addr, err, elapsed)
	}
	conn.Close()
	return fmt.Sprintf("✓ %s reachable (%s)", addr, elapsed)
}

// ── grep_regex ─────────────────────────────────────────────────────────────

func toolGrepRegex(pattern, directory, extension string) string {
	if pattern == "" {
		return "error: pattern is required"
	}
	if directory == "" {
		directory = "."
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "error compiling regex: " + err.Error()
	}

	var matches []string
	_ = filepath.WalkDir(directory, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", ".cache", "dist", "build", "memory":
				return filepath.SkipDir
			}
			return nil
		}
		if extension != "" && !strings.HasSuffix(d.Name(), extension) {
			return nil
		}
		info, _ := d.Info()
		if info != nil && info.Size() > 1*1024*1024 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if bytes.IndexByte(data[:min(512, len(data))], 0) >= 0 {
			return nil // binary
		}
		for i, line := range strings.Split(string(data), "\n") {
			if re.MatchString(line) {
				matches = append(matches, fmt.Sprintf("%s:%d: %s", path, i+1, strings.TrimSpace(line)))
				if len(matches) >= 100 {
					return fmt.Errorf("limit")
				}
			}
		}
		return nil
	})
	if len(matches) == 0 {
		return "no matches"
	}
	return strings.Join(matches, "\n")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ── take_screenshot ────────────────────────────────────────────────────────

func toolTakeScreenshot(rawURL string) string {
	if rawURL == "" {
		return "error: url is required"
	}
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		rawURL = "https://" + rawURL
	}
	path := takeBrowserScreenshot(rawURL, true)
	if strings.HasPrefix(path, "error") || strings.HasPrefix(path, "screenshot error") {
		return path
	}
	return fmt.Sprintf("screenshot saved: %s", path)
}
