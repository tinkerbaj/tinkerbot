package main

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ── base64 ─────────────────────────────────────────────────────────────────

func toolBase64Encode(text string) string {
	if text == "" {
		return "error: text is required"
	}
	return base64.StdEncoding.EncodeToString([]byte(text))
}

func toolBase64Decode(encoded string) string {
	if encoded == "" {
		return "error: encoded is required"
	}
	encoded = strings.TrimSpace(encoded)
	// Try standard then URL encoding.
	b, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		b, err = base64.URLEncoding.DecodeString(encoded)
		if err != nil {
			// Try without padding.
			b, err = base64.RawStdEncoding.DecodeString(encoded)
			if err != nil {
				return "error decoding base64: " + err.Error()
			}
		}
	}
	return string(b)
}

// ── hash_file ──────────────────────────────────────────────────────────────

func toolHashFile(path, algorithm string) string {
	if path == "" {
		return "error: path is required"
	}
	if algorithm == "" {
		algorithm = "sha256"
	}

	f, err := os.Open(path)
	if err != nil {
		return "error: " + err.Error()
	}
	defer f.Close()

	var h hash.Hash
	switch strings.ToLower(algorithm) {
	case "md5":
		h = md5.New()
	case "sha1":
		h = sha1.New()
	case "sha256", "sha-256":
		h = sha256.New()
	default:
		return fmt.Sprintf("error: unsupported algorithm %q (use md5, sha1, sha256)", algorithm)
	}

	if _, err := io.Copy(h, f); err != nil {
		return "error: " + err.Error()
	}
	return fmt.Sprintf("%x  %s", h.Sum(nil), path)
}

// ── find_todos ─────────────────────────────────────────────────────────────

var todoKeywords = []string{"TODO", "FIXME", "HACK", "BUG", "NOTE", "XXX", "OPTIMIZE", "REFACTOR"}

func toolFindTodos(directory string) string {
	if directory == "" {
		directory = "."
	}

	type entry struct {
		file string
		line int
		tag  string
		text string
	}
	var results []entry

	_ = filepath.WalkDir(directory, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "dist", "build", "memory":
				return filepath.SkipDir
			}
			return nil
		}
		info, _ := d.Info()
		if info != nil && info.Size() > 512*1024 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		for i, line := range strings.Split(string(data), "\n") {
			upper := strings.ToUpper(line)
			for _, kw := range todoKeywords {
				if idx := strings.Index(upper, kw); idx >= 0 {
					// Check it looks like a comment marker (preceded by non-alpha or start).
					if idx > 0 {
						ch := upper[idx-1]
						if ch >= 'A' && ch <= 'Z' {
							continue // part of a word, skip
						}
					}
					results = append(results, entry{
						file: path,
						line: i + 1,
						tag:  kw,
						text: strings.TrimSpace(line),
					})
					if len(results) >= 200 {
						return fmt.Errorf("limit")
					}
					break
				}
			}
		}
		return nil
	})

	if len(results) == 0 {
		return "no TODOs found"
	}

	// Group by file.
	type fileGroup struct {
		file    string
		entries []entry
	}
	groups := map[string]*fileGroup{}
	var order []string
	for _, e := range results {
		if _, ok := groups[e.file]; !ok {
			groups[e.file] = &fileGroup{file: e.file}
			order = append(order, e.file)
		}
		groups[e.file].entries = append(groups[e.file].entries, e)
	}

	var sb strings.Builder
	for _, f := range order {
		g := groups[f]
		sb.WriteString(fmt.Sprintf("%s (%d)\n", g.file, len(g.entries)))
		for _, e := range g.entries {
			sb.WriteString(fmt.Sprintf("  line %d  [%s]  %s\n", e.line, e.tag, e.text))
		}
	}
	return strings.TrimSpace(sb.String())
}

// ── diff_files ─────────────────────────────────────────────────────────────

func toolDiffFiles(pathA, pathB string) string {
	if pathA == "" || pathB == "" {
		return "error: path_a and path_b are required"
	}
	dataA, err := os.ReadFile(pathA)
	if err != nil {
		return "error reading " + pathA + ": " + err.Error()
	}
	dataB, err := os.ReadFile(pathB)
	if err != nil {
		return "error reading " + pathB + ": " + err.Error()
	}
	label := pathA + " vs " + pathB
	diff := computeDiff(label, string(dataA), string(dataB))
	if diff == "" {
		return "files are identical"
	}
	return diff
}
