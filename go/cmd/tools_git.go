package main

import (
	"fmt"
	"os/exec"
	"strings"
)

func gitRun(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func toolGitStatus() string {
	out, err := gitRun("status", "--short", "--branch")
	if err != nil {
		return "error: " + err.Error() + "\n" + out
	}
	if out == "" {
		return "working tree clean"
	}
	return out
}

func toolGitDiff(target, staged string) string {
	args := []string{"diff", "--stat", "-p"}
	useStat := false
	if staged == "true" || staged == "staged" || staged == "cached" {
		args = append(args, "--cached")
	}
	if target != "" && target != "." {
		args = append(args, target)
	}
	_ = useStat
	out, err := gitRun(args...)
	if err != nil && out == "" {
		return "error: " + err.Error()
	}
	if out == "" {
		return "no changes"
	}
	// Cap output to prevent flooding the context.
	const maxOut = 8000
	if len(out) > maxOut {
		out = out[:maxOut] + fmt.Sprintf("\n… truncated (%d chars total)", len(out))
	}
	return out
}

func toolGitLog(limitStr string) string {
	limit := 20
	if limitStr != "" {
		fmt.Sscanf(limitStr, "%d", &limit)
	}
	if limit > 100 {
		limit = 100
	}
	out, err := gitRun("log", fmt.Sprintf("--oneline"), fmt.Sprintf("-n%d", limit), "--decorate")
	if err != nil {
		return "error: " + err.Error() + "\n" + out
	}
	if out == "" {
		return "no commits yet"
	}
	return out
}

func toolGitCommit(message, files string) string {
	if message == "" {
		return "error: message is required"
	}

	// Stage files — either specific ones or all modified/new tracked files.
	var stageArgs []string
	if files != "" {
		for _, f := range strings.Split(files, ",") {
			f = strings.TrimSpace(f)
			if f != "" {
				stageArgs = append(stageArgs, f)
			}
		}
		out, err := gitRun(append([]string{"add", "--"}, stageArgs...)...)
		if err != nil {
			return "error staging files: " + err.Error() + "\n" + out
		}
	} else {
		out, err := gitRun("add", "-A")
		if err != nil {
			return "error staging all files: " + err.Error() + "\n" + out
		}
	}

	// Check if there is anything staged.
	staged, _ := gitRun("diff", "--cached", "--name-only")
	if staged == "" {
		return "nothing to commit (no staged changes)"
	}

	// Commit.
	out, err := gitRun("commit", "-m", message)
	if err != nil {
		return "error committing: " + err.Error() + "\n" + out
	}
	return gitMainBranchWarning() + out
}
