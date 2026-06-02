package main

import (
	"fmt"
	"regexp"
	"strings"
)

// ── command safety ─────────────────────────────────────────────────────────
//
// commandSafetyCheck is a best-effort guard against catastrophically destructive
// shell commands. It is NOT a complete sandbox — an agent with shell access can
// always find another path. The goal is to catch the most common accidents and
// jailbreak attempts, not to make the system impenetrable.

type safetyRule struct {
	re     *regexp.Regexp
	reason string
}

var cmdBlockRules = func() []safetyRule {
	defs := []struct{ pat, reason string }{
		// ── Root / home deletion ──────────────────────────────────────────
		// rm -rf / or rm -rf /* (destroy root filesystem)
		{`(?i)\brm\b.+-[rRfF]+.+\s(/\s*\*?\s*$|/\s*\*?\s*&&|\s/\s*\*?\s*;)`, "recursive delete of root filesystem"},
		// rm -rf ~ or rm -rf ~/ (destroy home directory)
		{`(?i)\brm\b.+-[rRfF]+.+\s(~\s*$|~/\s*$|~/\s+)`, "recursive delete of home directory"},
		// rm with --no-preserve-root (explicit bypass of system protection)
		{`(?i)\brm\b.*--no-preserve-root`, "explicit bypass of root protection"},
		// rm -rf $HOME
		{`(?i)\brm\b.+-[rRfF]+.+\$HOME/?(\s*$|/)`, "recursive delete of $HOME"},

		// ── Fork bomb ────────────────────────────────────────────────────
		{`:\(\)\s*\{\s*:\|:\s*&?\s*\}`, "fork bomb"},
		// Python fork bomb
		{`(?i)import\s+os.*os\.fork\(\)`, "fork bomb (Python)"},

		// ── Raw disk writes ───────────────────────────────────────────────
		// dd writing to a disk device
		{`(?i)\bdd\b.+of\s*=\s*/dev/(sd|hd|nvme|vd|xvd|mmcblk)[a-z0-9]`, "dd write to disk device"},
		// Redirect to disk device
		{`>\s*/dev/(sd|hd|nvme|vd|xvd|mmcblk|zero)[a-z0-9]`, "redirect output to disk/zero device"},

		// ── Filesystem tools ──────────────────────────────────────────────
		{`(?i)\bmkfs\b`, "filesystem format command (mkfs)"},
		{`(?i)\bwipefs\b`, "wipe filesystem signatures (wipefs)"},
		{`(?i)\bblkdiscard\b`, "block discard/erase (blkdiscard)"},
		{`(?i)\bfdisk\s`, "interactive disk partitioner (fdisk)"},
		{`(?i)\bgdisk\s`, "interactive disk partitioner (gdisk)"},
		// diskutil on macOS
		{`(?i)\bdiskutil\s+(eraseDisk|eraseVolume|zeroDisk|secureErase)`, "destructive diskutil command"},

		// ── System path destruction ───────────────────────────────────────
		// chmod 777 on / or system dirs
		{`(?i)\bchmod\b.+(777|a\+rwx)\s+/(\s|$)`, "chmod 777 on root"},
		// shred on critical system paths
		{`(?i)\bshred\b.+\s/(etc|usr|bin|lib|boot|sbin|root|home)(\s|/|$)`, "shred system path"},

		// ── Kill-all process commands ─────────────────────────────────────
		// kill -9 -1 (kill all processes)
		{`\bkill\b.*-9\s+-1\b`, "kill all processes (kill -9 -1)"},
		{`\bkill\b.*-KILL\s+-1\b`, "kill all processes (kill -KILL -1)"},
		// kill pid 1 (init/systemd) which reboots/breaks the system
		{`\bkill\b.*-9\s+1\b`, "kill init/systemd (pid 1)"},

		// ── Wiper tools ───────────────────────────────────────────────────
		{`(?i)\bswap-off\b.*-a\b`, "disable all swap (swapon -a)"},
		{`(?i)\b(nuke|dban|scrub)\b.+/dev/`, "disk wiping tool on device"},
	}
	rules := make([]safetyRule, len(defs))
	for i, d := range defs {
		rules[i] = safetyRule{
			re:     regexp.MustCompile(d.pat),
			reason: d.reason,
		}
	}
	return rules
}()

// commandSafetyCheck returns (true, reason) if the command matches a block rule.
// Checks both the raw command and the command with a leading "sudo" stripped.
func commandSafetyCheck(cmd string) (blocked bool, reason string) {
	candidates := []string{cmd}
	// Also check with sudo stripped so "sudo rm -rf /" is caught by the rm rule.
	if after, ok := strings.CutPrefix(cmd, "sudo "); ok {
		candidates = append(candidates, strings.TrimSpace(after))
	}
	if after, ok := strings.CutPrefix(cmd, "sudo\t"); ok {
		candidates = append(candidates, strings.TrimSpace(after))
	}
	for _, target := range candidates {
		for _, rule := range cmdBlockRules {
			if rule.re.MatchString(target) {
				return true, rule.reason
			}
		}
	}
	return false, ""
}

// ── SQL safety ─────────────────────────────────────────────────────────────
//
// sqlSafetyCheck blocks statements that could silently destroy data.
// Users who genuinely need to run these should use run_command with psql.

var sqlBlockRules = func() []safetyRule {
	defs := []struct{ pat, reason string }{
		// DROP of objects
		{`(?i)\bDROP\s+(TABLE|DATABASE|SCHEMA|INDEX|VIEW|SEQUENCE|TYPE|EXTENSION)\b`,
			"DROP statements are blocked — use db_schema to inspect, or run_command psql for destructive ops"},
		// DROP OWNED (drops all objects owned by a role)
		{`(?i)\bDROP\s+OWNED\b`, "DROP OWNED is blocked"},
		// TRUNCATE (instant row deletion, harder to recover than DELETE)
		{`(?i)\bTRUNCATE\b`, "TRUNCATE is blocked — use DELETE with a WHERE clause"},
		// DELETE without WHERE
		{`(?i)\bDELETE\s+FROM\s+\w`, "DELETE without WHERE is blocked — add a WHERE clause to limit scope"},
		// UPDATE without WHERE
		{`(?i)\bUPDATE\s+\w[\w."]*\s+SET\b`, "UPDATE without WHERE is blocked — add a WHERE clause to limit scope"},
		// Dangerous admin commands
		{`(?i)\bPG_TERMINATE_BACKEND\b`, "pg_terminate_backend is blocked"},
		{`(?i)\bALTER\s+SYSTEM\b`, "ALTER SYSTEM is blocked"},
	}
	rules := make([]safetyRule, len(defs))
	for i, d := range defs {
		rules[i] = safetyRule{
			re:     regexp.MustCompile(d.pat),
			reason: d.reason,
		}
	}
	return rules
}()

// sqlSafetyCheck returns (true, reason) if the query matches a block rule.
// Normalises whitespace before matching to catch multi-line queries.
func sqlSafetyCheck(query string) (blocked bool, reason string) {
	// Collapse whitespace so multiline queries match single-line patterns.
	q := strings.Join(strings.Fields(query), " ")

	whereRe := regexp.MustCompile(`(?i)\bWHERE\b`)
	trivialWhereRe := regexp.MustCompile(`(?i)\bWHERE\s+(1\s*=\s*1|true|'1'\s*=\s*'1')\s*$`)
	for _, rule := range sqlBlockRules {
		if rule.re.MatchString(q) {
			// For DELETE/UPDATE: allow if a real WHERE clause is present
			// but still block trivially-true WHERE conditions (WHERE 1=1, WHERE true).
			if strings.Contains(rule.reason, "DELETE without WHERE") ||
				strings.Contains(rule.reason, "UPDATE without WHERE") {
				if whereRe.MatchString(q) && !trivialWhereRe.MatchString(q) {
					continue // has a meaningful WHERE, allow
				}
				// No WHERE, or trivially-true WHERE — block it.
				if trivialWhereRe.MatchString(q) {
					return true, strings.Replace(rule.reason, "without WHERE", "with trivially-true WHERE (1=1 / WHERE true)", 1)
				}
			}
			return true, rule.reason
		}
	}
	return false, ""
}

// ── git safety ─────────────────────────────────────────────────────────────

// gitMainBranchWarning returns a non-empty warning string when the current
// branch is main or master, so callers can prepend it to the commit result.
func gitMainBranchWarning() string {
	branch, err := gitRun("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	branch = strings.TrimSpace(branch)
	if branch == "main" || branch == "master" {
		return fmt.Sprintf(
			"⚠ warning: committed directly to %q — consider using a feature branch.\n", branch)
	}
	return ""
}
