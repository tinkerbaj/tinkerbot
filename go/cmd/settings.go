package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const settingsFile = "settings.json"
const shellCapsFile = "shell_caps.json"

// AppSettings is persisted to settings.json.
type AppSettings struct {
	OS              string `json:"os"`               // "windows" or "linux"
	Model           string `json:"model"`            // "deepseek-v4-flash" or "deepseek-v4-pro"
	Thinking        bool   `json:"thinking"`         // enable & show reasoning content
	ThinkingEffort  string `json:"thinking_effort"`  // "low", "medium", "high" (default "medium")
	BrowserHeadless bool   `json:"browser_headless"` // true = silent background, false = visible CloakBrowser window
}

// ShellCaps records which external commands are available on the current machine.
// Persisted to shell_caps.json so we don't probe on every launch.
type ShellCaps struct {
	OS          string    `json:"os"`
	Shell       string    `json:"shell"`
	Available   []string  `json:"available"`
	Unavailable []string  `json:"unavailable"`
	ProbedAt    time.Time `json:"probed_at"`
}

// ── command probe lists ────────────────────────────────────────────────────

var windowsProbeList = []string{
	"git", "curl", "wget", "python", "python3", "node", "npm", "go",
	"docker", "kubectl", "terraform", "jq", "make", "head", "tail",
	"grep", "awk", "sed", "ssh", "rsync", "cargo", "ruby", "rg",
	"fzf", "bat", "delta", "gh", "az", "aws", "gcloud",
}

var linuxProbeList = []string{
	"git", "curl", "wget", "python", "python3", "node", "npm", "go",
	"docker", "kubectl", "terraform", "jq", "make", "head", "tail",
	"grep", "awk", "sed", "ssh", "rsync", "cargo", "ruby", "bash",
	"zsh", "fzf", "rg", "bat", "delta", "gh", "az", "aws", "gcloud",
	"systemctl", "journalctl", "nc", "nmap", "strace", "lsof",
}

// ── load / save settings ───────────────────────────────────────────────────

func LoadSettings() *AppSettings {
	data, err := os.ReadFile(settingsFile)
	if err == nil {
		var s AppSettings
		if json.Unmarshal(data, &s) == nil && (s.OS == "windows" || s.OS == "linux") {
			// migrate legacy model names
			if s.Model == "" || s.Model == "deepseek-chat" {
				s.Model = "deepseek-v4-flash"
			} else if s.Model == "deepseek-reasoner" {
				s.Model = "deepseek-v4-pro"
				s.Thinking = true
			}
			if s.ThinkingEffort == "" {
				s.ThinkingEffort = "medium"
			}
			// BrowserHeadless missing from old settings files — always default to true.
			// A missing JSON bool unmarshals to false, so we correct it here.
			if !s.BrowserHeadless {
				s.BrowserHeadless = true
				_ = SaveSettings(&s)
			}
			return &s
		}
	}
	s := &AppSettings{OS: detectedOS(), Model: "deepseek-v4-flash", Thinking: false, ThinkingEffort: "medium", BrowserHeadless: true}
	_ = SaveSettings(s)
	return s
}

func SaveSettings(s *AppSettings) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(settingsFile, data, 0o644)
}

func detectedOS() string {
	if runtime.GOOS == "windows" {
		return "windows"
	}
	return "linux"
}

// ── probe ──────────────────────────────────────────────────────────────────

// ProbeShellCaps checks which commands from the probe list exist in PATH.
func ProbeShellCaps(osName string) *ShellCaps {
	probeList := linuxProbeList
	shell := "bash"
	if osName == "windows" {
		probeList = windowsProbeList
		shell = "powershell"
	}

	var available, unavailable []string
	for _, cmd := range probeList {
		if _, err := exec.LookPath(cmd); err == nil {
			available = append(available, cmd)
		} else {
			unavailable = append(unavailable, cmd)
		}
	}

	return &ShellCaps{
		OS:          osName,
		Shell:       shell,
		Available:   available,
		Unavailable: unavailable,
		ProbedAt:    time.Now(),
	}
}

// LoadOrProbeShellCaps loads the cached caps file; re-probes if stale (>24h) or OS changed.
func LoadOrProbeShellCaps(s *AppSettings) *ShellCaps {
	data, err := os.ReadFile(shellCapsFile)
	if err == nil {
		var caps ShellCaps
		if json.Unmarshal(data, &caps) == nil &&
			caps.OS == s.OS &&
			time.Since(caps.ProbedAt) < 24*time.Hour {
			return &caps
		}
	}
	return reprobeAndSave(s.OS)
}

// ForceProbeShellCaps always re-probes regardless of cache age.
func ForceProbeShellCaps(s *AppSettings) *ShellCaps {
	return reprobeAndSave(s.OS)
}

func reprobeAndSave(osName string) *ShellCaps {
	caps := ProbeShellCaps(osName)
	if data, err := json.MarshalIndent(caps, "", "  "); err == nil {
		_ = os.WriteFile(shellCapsFile, data, 0o644)
	}
	return caps
}

// ── system prompt fragment ─────────────────────────────────────────────────

// BuildShellContext returns the shell environment paragraph injected into every
// system prompt so the model never has to guess what commands exist.
func BuildShellContext(caps *ShellCaps) string {
	var sb strings.Builder
	sb.WriteString("\n\nSHELL ENVIRONMENT\n")

	if caps.OS == "windows" {
		sb.WriteString("OS: Windows  Shell: PowerShell\n")
		sb.WriteString("PowerShell built-ins always available (no PATH check needed): " +
			"Get-ChildItem (ls/dir), Get-Content (cat), Set-Content, Write-Output (echo), " +
			"Copy-Item, Move-Item, Remove-Item, New-Item, Test-Path, " +
			"Select-String (grep-like), Measure-Object, Sort-Object, " +
			"ForEach-Object, Where-Object, Format-Table, Out-File.\n")
		sb.WriteString("PowerShell syntax: $env:VAR for env vars, backtick (`) for line continuation, " +
			"semicolon (;) to chain commands (not &&/||), $_ for pipeline variable.\n")
	} else {
		sb.WriteString("OS: Linux  Shell: bash\n")
		sb.WriteString("POSIX utilities always available: ls, cat, echo, mkdir, rm, cp, mv, " +
			"chmod, chown, find, sort, uniq, wc, xargs, tee, tr, cut, date, env.\n")
		sb.WriteString("Bash syntax: $VAR or ${VAR} for env vars, \\ for line continuation, " +
			"&& and || for conditional chaining.\n")
	}

	if len(caps.Available) > 0 {
		sb.WriteString("Available external commands: " + strings.Join(caps.Available, ", ") + "\n")
	}
	if len(caps.Unavailable) > 0 {
		sb.WriteString("NOT available — do not use: " + strings.Join(caps.Unavailable, ", ") + "\n")
	}
	sb.WriteString("If you are unsure whether a command exists, use list_directory or run_command " +
		"to check before relying on it. Update shell_caps.json if you discover a new command works.\n")

	return sb.String()
}

// ShellCapsStatus returns a short human-readable summary for display.
func ShellCapsStatus(caps *ShellCaps) string {
	return fmt.Sprintf("OS: %s  Shell: %s  Available: %d  Unavailable: %d  (probed %s ago)",
		caps.OS, caps.Shell,
		len(caps.Available), len(caps.Unavailable),
		time.Since(caps.ProbedAt).Round(time.Second),
	)
}
