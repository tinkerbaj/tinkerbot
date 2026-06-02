package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	memoryDir    = "memory"
	lessonsFile  = "memory/lessons.jsonl"
	feedbackFile = "memory/feedback.jsonl"
)

// Lesson is one insight extracted from a session reflection.
type Lesson struct {
	Timestamp time.Time `json:"ts"`
	Type      string    `json:"type"` // preference | mistake | pattern | fact
	Content   string    `json:"content"`
	Agent     string    `json:"agent"`
}

// FeedbackEntry records one user rating of an AI response.
type FeedbackEntry struct {
	Timestamp  time.Time `json:"ts"`
	UserPrompt string    `json:"user"`
	Response   string    `json:"response"`
	Rating     string    `json:"rating"`               // "good" | "bad"
	Correction string    `json:"correction,omitempty"` // optional correction text
	Agent      string    `json:"agent"`
}

// ── in-memory cache ────────────────────────────────────────────────────────

var memCacheMu sync.RWMutex
var memLessons []Lesson
var memFeedback []FeedbackEntry
var memCacheLoaded bool

func ensureMemoryDir() error {
	return os.MkdirAll(memoryDir, 0o755)
}

// invalidateMemCache marks the in-memory cache as stale.
func invalidateMemCache() {
	memCacheMu.Lock()
	memCacheLoaded = false
	memCacheMu.Unlock()
}

// ensureMemCacheLoaded reads lessons and feedback from disk if not already loaded.
func ensureMemCacheLoaded() {
	memCacheMu.Lock()
	defer memCacheMu.Unlock()
	if memCacheLoaded {
		return
	}
	memLessons = readAllLessons()
	memFeedback = readAllFeedback()
	memCacheLoaded = true
}

func readAllLessons() []Lesson {
	f, err := os.Open(lessonsFile)
	if err != nil {
		return nil
	}
	defer f.Close()
	var all []Lesson
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var l Lesson
		if json.Unmarshal(sc.Bytes(), &l) == nil && strings.TrimSpace(l.Content) != "" {
			all = append(all, l)
		}
	}
	return all
}

func readAllFeedback() []FeedbackEntry {
	f, err := os.Open(feedbackFile)
	if err != nil {
		return nil
	}
	defer f.Close()
	cutoff := time.Now().AddDate(0, 0, -90)
	var all []FeedbackEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e FeedbackEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Timestamp.After(cutoff) {
			all = append(all, e)
		}
	}
	return all
}

// AppendLesson appends one lesson to lessons.jsonl, skipping exact duplicates.
func AppendLesson(l Lesson) error {
	ensureMemCacheLoaded()
	// Deduplicate: skip if the same content already exists.
	norm := strings.ToLower(strings.TrimSpace(l.Content))
	memCacheMu.RLock()
	for _, existing := range memLessons {
		if strings.ToLower(strings.TrimSpace(existing.Content)) == norm {
			memCacheMu.RUnlock()
			return nil
		}
	}
	memCacheMu.RUnlock()

	if err := ensureMemoryDir(); err != nil {
		return err
	}
	f, err := os.OpenFile(lessonsFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := json.NewEncoder(f).Encode(l); err != nil {
		return err
	}
	invalidateMemCache()
	return nil
}

// AppendFeedback appends one feedback entry to feedback.jsonl.
func AppendFeedback(e FeedbackEntry) error {
	// Truncate before storing to keep file size manageable.
	e.UserPrompt = memTruncate(e.UserPrompt, 500)
	e.Response = memTruncate(e.Response, 1000)
	if err := ensureMemoryDir(); err != nil {
		return err
	}
	f, err := os.OpenFile(feedbackFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := json.NewEncoder(f).Encode(e); err != nil {
		return err
	}
	invalidateMemCache()
	return nil
}

// LoadRecentLessons returns the last n lessons, using the in-memory cache.
func LoadRecentLessons(n int) []Lesson {
	ensureMemCacheLoaded()
	memCacheMu.RLock()
	all := memLessons
	memCacheMu.RUnlock()
	if len(all) > n {
		return all[len(all)-n:]
	}
	return all
}

// LoadRecentFeedback returns the last n feedback entries, using the in-memory cache.
func LoadRecentFeedback(n int) []FeedbackEntry {
	ensureMemCacheLoaded()
	memCacheMu.RLock()
	all := memFeedback
	memCacheMu.RUnlock()
	if len(all) > n {
		return all[len(all)-n:]
	}
	return all
}

// FormatMemoryContext builds the system-prompt section injected from stored memory.
func FormatMemoryContext(lessons []Lesson, feedback []FeedbackEntry) string {
	if len(lessons) == 0 && len(feedback) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("\n\n━━━ LEARNED FROM PAST SESSIONS ━━━\n")
	sb.WriteString("Apply these lessons every turn — they are verified from real interactions.\n\n")

	byType := map[string][]string{}
	for _, l := range lessons {
		byType[l.Type] = append(byType[l.Type], l.Content)
	}
	for _, o := range []struct{ key, label string }{
		{"preference", "User preferences"},
		{"pattern", "What works well"},
		{"mistake", "Mistakes to avoid"},
		{"fact", "Project knowledge"},
	} {
		items := byType[o.key]
		if len(items) == 0 {
			continue
		}
		sb.WriteString(o.label + ":\n")
		for _, item := range items {
			sb.WriteString("  • " + item + "\n")
		}
		sb.WriteString("\n")
	}

	// Append explicit user corrections from bad feedback.
	var corrections []FeedbackEntry
	for _, e := range feedback {
		if e.Rating == "bad" && e.Correction != "" {
			corrections = append(corrections, e)
		}
	}
	if len(corrections) > 0 {
		sb.WriteString("User corrections (do not repeat these mistakes):\n")
		for _, e := range corrections {
			sb.WriteString(fmt.Sprintf("  • When asked %q — user corrected: %q\n",
				memTruncate(e.UserPrompt, 70), memTruncate(e.Correction, 80)))
		}
		sb.WriteString("\n")
	}

	sb.WriteString("━━━ END LEARNED ━━━")
	return sb.String()
}

// MemoryStats returns a short human-readable summary of stored memory.
func MemoryStats() string {
	ensureMemCacheLoaded()
	memCacheMu.RLock()
	lessons := memLessons
	feedback := memFeedback
	memCacheMu.RUnlock()
	good, bad := 0, 0
	for _, f := range feedback {
		switch f.Rating {
		case "good":
			good++
		case "bad":
			bad++
		}
	}
	return fmt.Sprintf("%d lessons · %d👍 %d👎 feedback entries", len(lessons), good, bad)
}

// ClearMemory truncates both memory files and invalidates the cache.
func ClearMemory() error {
	if err := ensureMemoryDir(); err != nil {
		return err
	}
	if err := os.WriteFile(lessonsFile, nil, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(feedbackFile, nil, 0o644); err != nil {
		return err
	}
	invalidateMemCache()
	return nil
}

func memTruncate(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
