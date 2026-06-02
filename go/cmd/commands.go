package main

import "strings"

// SlashCommand is one entry shown in the / popup menu.
type SlashCommand struct {
	Command  string // full text that gets executed on Enter
	Label    string // short label shown bold in the menu
	Desc     string // description shown dimmed
	Category string
}

var allCommands []*SlashCommand

func init() {
	// ── utility ───────────────────────────────────────────────────────────
	allCommands = append(allCommands,
		&SlashCommand{
			Command:  "/agents",
			Label:    "/agents",
			Desc:     "list all available specialist agents",
			Category: "Utility",
		},
		&SlashCommand{
			Command:  "/mcps",
			Label:    "/mcps",
			Desc:     "list all loaded MCP servers, their tools, and cache status",
			Category: "Utility",
		},
		&SlashCommand{
			Command:  "/dream",
			Label:    "/dream",
			Desc:     "start / stop dream mode (runs until Ctrl+D)",
			Category: "Utility",
		},
		&SlashCommand{
			Command:  "/dream 3",
			Label:    "/dream <N>",
			Desc:     "run dream mode for exactly N cycles then stop automatically",
			Category: "Utility",
		},
		&SlashCommand{
			Command:  "/mouse",
			Label:    "/mouse",
			Desc:     "toggle mouse scroll on/off (off = text selection enabled, on = mouse wheel scrolls chat)",
			Category: "Utility",
		},
		&SlashCommand{
			Command:  "/copy",
			Label:    "/copy",
			Desc:     "copy the last assistant response to the system clipboard",
			Category: "Utility",
		},
		&SlashCommand{
			Command:  "/export",
			Label:    "/export",
			Desc:     "save the full conversation to a markdown file (conversation_<timestamp>.md)",
			Category: "Utility",
		},
		&SlashCommand{
			Command:  "/reflect",
			Label:    "/reflect",
			Desc:     "reflect on this session and save lessons to memory/ (Level 1 learning)",
			Category: "Memory",
		},
		&SlashCommand{
			Command:  "/memory",
			Label:    "/memory",
			Desc:     "show stored lessons and feedback statistics",
			Category: "Memory",
		},
		&SlashCommand{
			Command:  "/memory clear",
			Label:    "/memory clear",
			Desc:     "wipe all stored lessons and feedback entries",
			Category: "Memory",
		},
		&SlashCommand{
			Command:  "/clear",
			Label:    "/clear",
			Desc:     "clear conversation history and start fresh",
			Category: "Utility",
		},
		&SlashCommand{
			Command:  "/help",
			Label:    "/help",
			Desc:     "show keyboard shortcuts and available commands",
			Category: "Utility",
		},
		&SlashCommand{
			Command:  "/kanban",
			Label:    "/kanban",
			Desc:     "open the Kanban board in your browser",
			Category: "Utility",
		},
		&SlashCommand{
			Command:  "/kanban clear-done",
			Label:    "/kanban clear-done",
			Desc:     "delete all tasks in the Done column",
			Category: "Utility",
		},
	)

	// ── settings ─────────────────────────────────────────────────────────────
	allCommands = append(allCommands,
		&SlashCommand{
			Command:  "/settings",
			Label:    "/settings",
			Desc:     "show all settings (model, thinking, OS, shell commands)",
			Category: "Settings",
		},
		&SlashCommand{
			Command:  "/settings os windows",
			Label:    "/settings os windows",
			Desc:     "switch to Windows/PowerShell mode",
			Category: "Settings",
		},
		&SlashCommand{
			Command:  "/settings os linux",
			Label:    "/settings os linux",
			Desc:     "switch to Linux/bash mode",
			Category: "Settings",
		},
		&SlashCommand{
			Command:  "/settings probe",
			Label:    "/settings probe",
			Desc:     "re-scan PATH and update shell_caps.json",
			Category: "Settings",
		},
		&SlashCommand{
			Command:  "/model deepseek-v4-flash",
			Label:    "/model deepseek-v4-flash",
			Desc:     "DeepSeek V4 Flash — fast & cheap ($0.14/M in · $0.28/M out)",
			Category: "Settings",
		},
		&SlashCommand{
			Command:  "/model deepseek-v4-pro",
			Label:    "/model deepseek-v4-pro",
			Desc:     "DeepSeek V4 Pro — more capable ($0.435/M in · $0.87/M out)",
			Category: "Settings",
		},
		&SlashCommand{
			Command:  "/thinking",
			Label:    "/thinking",
			Desc:     "toggle thinking on/off (works with both V4 models)",
			Category: "Settings",
		},
		&SlashCommand{
			Command:  "/thinking low",
			Label:    "/thinking low",
			Desc:     "enable thinking with low reasoning effort",
			Category: "Settings",
		},
		&SlashCommand{
			Command:  "/thinking medium",
			Label:    "/thinking medium",
			Desc:     "enable thinking with medium reasoning effort (default)",
			Category: "Settings",
		},
		&SlashCommand{
			Command:  "/thinking high",
			Label:    "/thinking high",
			Desc:     "enable thinking with high reasoning effort",
			Category: "Settings",
		},
	)

	// ── browser / screenshot ──────────────────────────────────────────────
	allCommands = append(allCommands,
		&SlashCommand{
			Command:  "/screenshot <url>",
			Label:    "/screenshot <url>",
			Desc:     "take a screenshot of a URL and store it to disk, then ask what you'd like to know about it",
			Category: "Browser",
		},
		&SlashCommand{
			Command:  "/readpage <url>",
			Label:    "/readpage <url>",
			Desc:     "navigate to a URL, screenshot it, and use AI vision to extract/read the text content",
			Category: "Browser",
		},
	)

	// ── one entry per agent profile ───────────────────────────────────────
	for _, p := range allProfiles {
		allCommands = append(allCommands, &SlashCommand{
			Command:  "/agent " + p.Name,
			Label:    "/agent " + p.Name,
			Desc:     p.Emoji + "  " + p.DisplayName + " — " + p.Description,
			Category: "Agent",
		})
	}

	// ── lofi ─────────────────────────────────────────────────────────────
	allCommands = append(allCommands, &SlashCommand{
		Command:  "/lofi",
		Label:    "/lofi",
		Desc:     "open a random lofi YouTube video in your browser",
		Category: "Utility",
	})

	// ── skills ────────────────────────────────────────────────────────────
	allCommands = append(allCommands, &SlashCommand{
		Command:  "/skills",
		Label:    "/skills",
		Desc:     "list all available skills",
		Category: "Skill",
	},
		&SlashCommand{
			Command:  "/skill browse",
			Label:    "/skill browse",
			Desc:     "browse a URL or research a topic using CloakBrowser",
			Category: "Skill",
		})
	for _, s := range allSkills {
		allCommands = append(allCommands, &SlashCommand{
			Command:  "/skill " + s.Name,
			Label:    "/skill " + s.Name,
			Desc:     s.Desc,
			Category: "Skill",
		})
	}
}

// FilterCommands returns commands whose Command or Desc contains the query.
// input is the raw input string starting with "/".
func FilterCommands(input string) []*SlashCommand {
	lower := strings.ToLower(strings.TrimSpace(input))
	if lower == "/" {
		return allCommands
	}
	var out []*SlashCommand
	for _, c := range allCommands {
		if strings.HasPrefix(strings.ToLower(c.Command), lower) ||
			strings.Contains(strings.ToLower(c.Desc), lower[1:]) {
			out = append(out, c)
		}
	}
	return out
}
