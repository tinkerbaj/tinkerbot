package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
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

func ensureMemoryDir() error {
	return os.MkdirAll(memoryDir, 0o755)
}

// AppendLesson appends one lesson to lessons.jsonl.
func AppendLesson(l Lesson) error {
	if err := ensureMemoryDir(); err != nil {
		return err
	}
	f, err := os.OpenFile(lessonsFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewEncoder(f).Encode(l)
}

// AppendFeedback appends one feedback entry to feedback.jsonl.
func AppendFeedback(e FeedbackEntry) error {
	if err := ensureMemoryDir(); err != nil {
		return err
	}
	f, err := os.OpenFile(feedbackFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewEncoder(f).Encode(e)
}

// LoadRecentLessons reads the last n lessons from lessons.jsonl.
func LoadRecentLessons(n int) []Lesson {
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
	if len(all) > n {
		return all[len(all)-n:]
	}
	return all
}

// LoadRecentFeedback reads the last n feedback entries from feedback.jsonl.
func LoadRecentFeedback(n int) []FeedbackEntry {
	f, err := os.Open(feedbackFile)
	if err != nil {
		return nil
	}
	defer f.Close()
	var all []FeedbackEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e FeedbackEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			all = append(all, e)
		}
	}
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
	lessons := LoadRecentLessons(9999)
	feedback := LoadRecentFeedback(9999)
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

func memTruncate(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
