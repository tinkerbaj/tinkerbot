package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ── globMatch ─────────────────────────────────────────────────────────────────

func TestGlobMatch(t *testing.T) {
	cases := []struct {
		pattern string
		path    string
		want    bool
	}{
		// No ** — stdlib Match
		{"*.go", "main.go", true},
		{"*.go", "main.ts", false},
		{"cmd/*.go", "cmd/main.go", true},
		{"cmd/*.go", "sub/cmd/main.go", false},
		// Single **
		{"**/*.go", "main.go", true},
		{"**/*.go", "cmd/main.go", true},
		{"**/*.go", "a/b/c/main.go", true},
		{"**/*.go", "main.ts", false},
		{"cmd/**/*.go", "cmd/sub/main.go", true},
		{"cmd/**/*.go", "cmd/main.go", true},
		{"cmd/**/*.go", "other/main.go", false},
		// Multiple **
		{"src/**/tests/**/*.go", "src/pkg/tests/unit/foo_test.go", true},
		{"src/**/tests/**/*.go", "src/tests/foo_test.go", true},
		{"src/**/tests/**/*.go", "src/pkg/foo.go", false},
		// Exact match
		{"cmd/main.go", "cmd/main.go", true},
		{"cmd/main.go", "cmd/other.go", false},
		// ** at end matches everything
		{"cmd/**", "cmd/a/b/c/d.go", true},
		{"cmd/**", "other/main.go", false},
	}
	for _, c := range cases {
		got := globMatch(c.pattern, c.path)
		if got != c.want {
			t.Errorf("globMatch(%q, %q) = %v; want %v", c.pattern, c.path, got, c.want)
		}
	}
}

// ── repairControlChars ────────────────────────────────────────────────────────

func TestRepairControlChars(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{`{"k":"v"}`, `{"k":"v"}`},
		{"{\"k\":\"line1\nline2\"}", `{"k":"line1\nline2"}`},
		{"{\"k\":\"a\tb\"}", `{"k":"a\tb"}`},
		{"{\"k\":\"a\rb\"}", `{"k":"a\rb"}`},
		// Control chars outside strings are left alone (they're already invalid JSON anyway)
		{`{"k":` + "\n" + `"v"}`, `{"k":` + "\n" + `"v"}`},
	}
	for _, c := range cases {
		got := repairControlChars(c.input)
		if got != c.want {
			t.Errorf("repairControlChars(%q) = %q; want %q", c.input, got, c.want)
		}
	}
}

// ── safePathGuard ─────────────────────────────────────────────────────────────

func TestSafePathGuard(t *testing.T) {
	systemPaths := []string{
		"/etc/passwd",
		"/etc/cron.d/evil",
		"/sys/kernel/config",
		"/proc/self/mem",
		"/bin/sh",
		"/usr/bin/python3",
		"/sbin/init",
		"/boot/grub/grub.cfg",
		"/dev/null",
		"/lib/x86_64-linux-gnu/libc.so.6",
	}
	for _, p := range systemPaths {
		if err := safePathGuard(p); err == nil {
			t.Errorf("safePathGuard(%q) should have returned an error", p)
		}
	}

	// Relative and home paths should be allowed.
	safePaths := []string{
		"output.txt",
		"subdir/file.go",
		"../../project/file.go", // outside cwd but not a system path
	}
	for _, p := range safePaths {
		if err := safePathGuard(p); err != nil {
			t.Errorf("safePathGuard(%q) returned unexpected error: %v", p, err)
		}
	}
}

// ── toolReadFile ──────────────────────────────────────────────────────────────

func TestToolReadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.txt")
	lines := make([]string, 20)
	for i := range lines {
		lines[i] = strings.Repeat("x", 10)
	}
	_ = os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)

	t.Run("full read", func(t *testing.T) {
		out := toolReadFile(path, "", "")
		if !strings.Contains(out, "   1  ") {
			t.Error("expected line 1 in output")
		}
		if !strings.Contains(out, "  20  ") {
			t.Error("expected line 20 in output")
		}
	})

	t.Run("range read", func(t *testing.T) {
		out := toolReadFile(path, "5", "8")
		if !strings.Contains(out, "   5  ") {
			t.Error("expected line 5 in output")
		}
		if !strings.Contains(out, "   8  ") {
			t.Error("expected line 8 in output")
		}
		if strings.Contains(out, "   4  ") {
			t.Error("line 4 should not appear in a 5-8 range read")
		}
		if strings.Contains(out, "   9  ") {
			t.Error("line 9 should not appear in a 5-8 range read")
		}
	})

	t.Run("start beyond end of file", func(t *testing.T) {
		out := toolReadFile(path, "999", "")
		if !strings.HasPrefix(out, "error:") {
			t.Errorf("expected error for out-of-range start, got: %s", out)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		out := toolReadFile(filepath.Join(dir, "nope.txt"), "", "")
		if !strings.HasPrefix(out, "error:") {
			t.Errorf("expected error for missing file, got: %s", out)
		}
	})
}

// ── toolPatchFile ─────────────────────────────────────────────────────────────

func TestToolPatchFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "patch_me.txt")
	original := "line one\nline two\nline three\n"
	_ = os.WriteFile(path, []byte(original), 0o644)

	t.Run("happy path", func(t *testing.T) {
		result := toolPatchFile(path, "line two", "LINE TWO")
		if strings.HasPrefix(result, "error") {
			t.Fatalf("unexpected error: %s", result)
		}
		data, _ := os.ReadFile(path)
		if !strings.Contains(string(data), "LINE TWO") {
			t.Error("patch did not apply")
		}
	})

	t.Run("not found", func(t *testing.T) {
		result := toolPatchFile(path, "does not exist", "replacement")
		if !strings.HasPrefix(result, "error") {
			t.Errorf("expected error for missing old_string, got: %s", result)
		}
	})

	t.Run("duplicate old_string", func(t *testing.T) {
		dup := filepath.Join(dir, "dup.txt")
		_ = os.WriteFile(dup, []byte("aa\naa\n"), 0o644)
		result := toolPatchFile(dup, "aa", "bb")
		if !strings.HasPrefix(result, "error") {
			t.Errorf("expected error for ambiguous old_string, got: %s", result)
		}
	})
}

// ── toolAppendFile ────────────────────────────────────────────────────────────

func TestToolAppendFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log.txt")

	r1 := toolAppendFile(path, "first\n")
	if strings.HasPrefix(r1, "error") {
		t.Fatalf("unexpected error on first append: %s", r1)
	}
	r2 := toolAppendFile(path, "second\n")
	if strings.HasPrefix(r2, "error") {
		t.Fatalf("unexpected error on second append: %s", r2)
	}

	data, _ := os.ReadFile(path)
	got := string(data)
	if got != "first\nsecond\n" {
		t.Errorf("unexpected file content: %q", got)
	}
}

// ── addCommas ─────────────────────────────────────────────────────────────────

func TestAddCommas(t *testing.T) {
	cases := []struct{ in, want string }{
		{"0", "0"},
		{"999", "999"},
		{"1000", "1,000"},
		{"12345", "12,345"},
		{"1234567", "1,234,567"},
		{"97543", "97,543"},
	}
	for _, c := range cases {
		got := addCommas(c.in)
		if got != c.want {
			t.Errorf("addCommas(%q) = %q; want %q", c.in, got, c.want)
		}
	}
}

// ── AppendLesson deduplication ────────────────────────────────────────────────

func TestAppendLessonDedup(t *testing.T) {
	// Use a temp dir as memory dir for isolation.
	dir := t.TempDir()
	origDir := memoryDir
	origLessons := lessonsFile
	// Override package-level constants via a local test-only approach:
	// We can't reassign constants, so we test through the actual file path by
	// changing cwd to the temp dir for this test.
	origWd, _ := os.Getwd()
	_ = os.Chdir(dir)
	defer func() {
		_ = os.Chdir(origWd)
		// Restore any global state.
		_ = origDir
		_ = origLessons
		invalidateMemCache()
	}()
	invalidateMemCache()

	l := Lesson{Type: "fact", Content: "  Hello World  ", Agent: "test"}

	if err := AppendLesson(l); err != nil {
		t.Fatalf("first append failed: %v", err)
	}
	if err := AppendLesson(l); err != nil {
		t.Fatalf("second append failed: %v", err)
	}
	// Different casing — should still be a duplicate.
	l2 := l
	l2.Content = "hello world"
	if err := AppendLesson(l2); err != nil {
		t.Fatalf("third append (lower) failed: %v", err)
	}

	got := LoadRecentLessons(100)
	if len(got) != 1 {
		t.Errorf("expected 1 lesson after dedup, got %d", len(got))
	}
}
