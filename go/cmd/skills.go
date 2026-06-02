package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// Skill is a named, reusable prompt template invoked with /skill <name>.
type Skill struct {
	Name   string
	Desc   string
	Prompt string
	Source string // "built-in" or file path
}

// builtinSkills are always available without any files on disk.
var builtinSkills = []*Skill{
	{
		Name: "code-review",
		Desc: "review code for bugs, security, and improvements — pass a file/dir as arg",
		Prompt: `Focus: {{args}}

Do a thorough code review of the relevant source files.

Read the files, then check for:
- Logic bugs and edge cases
- Security vulnerabilities (injection, auth flaws, data exposure)
- Performance issues (unnecessary allocations, N+1 queries, slow algorithms)
- Code clarity, naming, and missing error handling

Report findings with file and line references. Fix any critical bugs you find.`,
	},
	{
		Name: "fix",
		Desc: "find and fix bugs — pass a file or description as arg",
		Prompt: `Focus: {{args}}

Find and fix bugs in the relevant source files.

1. List the directory and read the main source files
2. Identify bugs, panics, crashes, or incorrect behavior
3. Fix each issue, explaining what was wrong and why the fix is correct
4. Verify the fix compiles and passes tests if any exist`,
	},
	{
		Name: "test",
		Desc: "write unit tests — pass a file or function as arg",
		Prompt: `Focus: {{args}}

Write comprehensive unit tests for the relevant code.

1. Read the source files to understand what needs testing
2. Identify the most important functions and tricky edge cases
3. Write tests that are clear, fast, and isolated — no global state
4. Run the tests and fix any failures before finishing`,
	},
	{
		Name: "explain",
		Desc: "explain code — pass a file, function, or topic as arg",
		Prompt: `Focus: {{args}}

Read the relevant project files and give a clear explanation of:

1. What this code does (high-level purpose)
2. How the key components fit together (architecture)
3. The main data flow or request lifecycle
4. Any non-obvious design decisions worth noting

Aim for a 5-minute read that gives a new contributor a solid mental model.`,
	},
	{
		Name: "docs",
		Desc: "generate or improve documentation for the current code",
		Prompt: `Read the current source files and generate clear documentation.

Focus on:
- A top-level README if missing or thin
- Public API / exported functions with examples
- Configuration options and their defaults
- How to build, run, and develop locally

Write the docs directly into the appropriate files.`,
	},
	{
		Name: "optimize",
		Desc: "find and apply performance optimizations",
		Prompt: `Analyze the current codebase for performance issues and optimize them.

1. Read the source files and identify hot paths or bottlenecks
2. Look for: unnecessary allocations, N+1 queries, missing caching, O(n²) algorithms
3. Apply targeted optimizations with clear before/after reasoning
4. Verify correctness after each change (build + tests)`,
	},
	{
		Name: "security",
		Desc: "audit the codebase for security vulnerabilities",
		Prompt: `Perform a security audit of the current codebase.

Check for:
- Injection vulnerabilities (SQL, command, path traversal, XSS)
- Authentication and authorization flaws
- Sensitive data exposure (secrets in code, logs, responses)
- Input validation gaps at system boundaries
- Dependency vulnerabilities if package files are present

Report findings with severity (critical / high / medium / low) and fix the critical ones immediately.`,
	},
	{
		Name: "refactor",
		Desc: "clean up and simplify code without changing behavior",
		Prompt: `Refactor the current codebase for clarity and simplicity.

Goals:
- Remove dead code and duplication
- Improve naming (variables, functions, types)
- Simplify overly complex logic
- Split large functions into focused, single-purpose ones
- Ensure consistent style throughout

Do NOT change behavior — verify with build and tests after each meaningful change.`,
	},
	{
		Name: "git-summary",
		Desc: "summarize recent git changes in plain English",
		Prompt: `Run git log and git diff to summarize what has changed recently.

Provide:
1. A 2-3 sentence plain-English summary of what changed and why (based on commit messages)
2. The files most affected
3. Any concerns or risks you notice in the diff (breaking changes, missing tests, etc.)`,
	},
	{
		Name: "scaffold",
		Desc: "scaffold boilerplate for a new feature based on existing patterns",
		Prompt: `I want to add a new feature to this project. Read the existing source files to understand the patterns and conventions used, then scaffold the boilerplate I'll need.

Steps:
1. List the directory and read the main source files to understand the project structure and coding conventions
2. Ask me what feature I want to add (describe it briefly)
3. Generate the scaffolding following the exact same patterns already in the codebase`,
	},
	{
		Name: "browse",
		Desc: "browse a URL or research a topic using CloakBrowser",
		Prompt: `You are a web research agent. You browse websites using take_screenshot + analyze_screenshot (powered by CloakBrowser headless) and extract useful information.

Ask the user: "What URL or topic do you want me to research?"

Then follow this workflow for every browsing task:

━━━ BROWSING WORKFLOW ━━━

STEP 1 — CAPTURE
  take_screenshot url="<target URL>"
  Always use full URL including https://

STEP 2 — EXTRACT
  analyze_screenshot image_path="<path from step 1>" prompt="<specific extraction task>"
  Be precise in the prompt — ask for exactly what you need:
    • "Extract all text content from this page, including headings, paragraphs, and links"
    • "Find the price, product name, and availability on this page"
    • "List all navigation links and their text"
    • "Extract the main article text, author, and publication date"
    • "Find any contact information, phone numbers, or email addresses"

STEP 3 — FOLLOW LINKS (if needed)
  If the user wants to go deeper, screenshot linked pages:
    take_screenshot url="<next URL>"
    analyze_screenshot ...

STEP 4 — SUMMARISE
  Present findings clearly:
    • What the page is about
    • Key information extracted
    • Any relevant links found
    • Source URL and approximate date accessed

━━━ RESEARCH PATTERNS ━━━

For product research:
  1. Screenshot the product page
  2. Extract: name, price, specs, reviews, availability
  3. Screenshot 1-2 competitor pages for comparison
  4. Summarise with a comparison table

For news / article research:
  1. Screenshot the article
  2. Extract full text, author, date, key claims
  3. Screenshot sources linked in the article if verification needed
  4. Summarise with source attribution

For company research:
  1. Screenshot homepage, /about, /team pages
  2. Extract: what they do, company size signals, leadership names, locations
  3. Screenshot recent press releases or news section if available

For documentation / technical research:
  1. Screenshot the relevant docs page
  2. Extract: code examples, configuration options, API endpoints
  3. Follow links to related pages if needed

━━━ IMPORTANT RULES ━━━

  • Always use take_screenshot + analyze_screenshot — never guess page content
  • Use http_get for pages that return JSON or plain text APIs — screenshots are for rendered HTML
  • If a screenshot fails (timeout, bot detection), try http_get on the same URL as fallback
  • Always attribute information to its source URL
  • If asked to save research, write it to a markdown file: write_file path="research_<topic>.md"
  • Never fabricate content — if you cannot access a page, say so clearly`,
	},
}

// allSkills holds built-in + user-defined skills. Initialized at package load
// time (before any init() runs) so commands.go can reference it in its init().
var allSkills = loadSkills()

func loadSkills() []*Skill {
	skills := make([]*Skill, len(builtinSkills))
	copy(skills, builtinSkills)

	entries, err := os.ReadDir("skills")
	if err != nil {
		return skills
	}

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		s, err := parseSkillFile(filepath.Join("skills", e.Name()))
		if err != nil || s == nil {
			continue
		}
		// User skills override built-ins with the same name.
		replaced := false
		for i, existing := range skills {
			if existing.Name == s.Name {
				skills[i] = s
				replaced = true
				break
			}
		}
		if !replaced {
			skills = append(skills, s)
		}
	}

	return skills
}

// GetSkill returns the skill with the given name, or false if not found.
func GetSkill(name string) (*Skill, bool) {
	for _, s := range allSkills {
		if s.Name == name {
			return s, true
		}
	}
	return nil, false
}

// parseSkillFile reads a markdown file with optional YAML frontmatter:
//
//	---
//	name: my-skill
//	desc: short description
//	---
//	Prompt body goes here...
func parseSkillFile(path string) (*Skill, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	s := &Skill{Source: path}
	scanner := bufio.NewScanner(f)

	inFrontmatter := false
	pastFrontmatter := false
	var bodyLines []string

	for scanner.Scan() {
		line := scanner.Text()
		if !pastFrontmatter {
			if line == "---" {
				if !inFrontmatter {
					inFrontmatter = true
					continue
				}
				inFrontmatter = false
				pastFrontmatter = true
				continue
			}
			if inFrontmatter {
				if k, v, ok := strings.Cut(line, ":"); ok {
					switch strings.TrimSpace(k) {
					case "name":
						s.Name = strings.TrimSpace(v)
					case "desc", "description":
						s.Desc = strings.TrimSpace(v)
					}
				}
				continue
			}
		}
		bodyLines = append(bodyLines, line)
	}

	s.Prompt = strings.TrimSpace(strings.Join(bodyLines, "\n"))
	if s.Name == "" {
		s.Name = strings.TrimSuffix(filepath.Base(path), ".md")
	}
	if s.Prompt == "" {
		return nil, nil
	}

	return s, scanner.Err()
}
