package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	openai "github.com/sashabaranov/go-openai"
)

// ── styles ─────────────────────────────────────────────────────────────────

var (
	headerStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#FF6B6B")).
			Padding(0, 1)

	dreamHeaderStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#FED7D7")).
				Padding(0, 1)

	vpBorderStyle = lipgloss.NewStyle().
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#374151"))

	inputBorderActive = lipgloss.NewStyle().
				BorderStyle(lipgloss.RoundedBorder()).
				BorderForeground(lipgloss.Color("#E53E3E"))

	inputBorderIdle = lipgloss.NewStyle().
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#374151"))

	inputBorderDream = lipgloss.NewStyle().
				BorderStyle(lipgloss.RoundedBorder()).
				BorderForeground(lipgloss.Color("#FC8181"))

	userLabelStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#10B981"))

	assistantLabelStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#FCA5A5"))

	dreamLabelStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#FF6B6B"))

	toolLabelStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#F59E0B"))

	skillLabelStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#34D399"))

	dimStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#6B7280"))

	errStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FF2D2D"))

	statusOkStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#4B5563")).
			Padding(0, 1)

	statusBusyStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FF6B6B")).
			Italic(true).
			Padding(0, 1)

	dreamStatusStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#FEB2B2")).
				Italic(true).
				Padding(0, 1)

	cursorStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#E53E3E"))

	sessionInfoStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#9B2C2C")).
				Padding(0, 1)

	thinkingStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#92400E")).
			Italic(true)

	// slash menu
	slashBorderStyle = lipgloss.NewStyle().
				BorderStyle(lipgloss.RoundedBorder()).
				BorderForeground(lipgloss.Color("#E53E3E"))

	slashSelStyle = lipgloss.NewStyle().
			Background(lipgloss.Color("#742A2A")).
			Foreground(lipgloss.Color("#FED7D7")).
			Bold(true)

	slashCmdStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FF6B6B")).
			Bold(true)

	slashDescStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#6B7280"))

	slashCatStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#6B7280")).
			Italic(true)

	feedbackBtnStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#F59E0B"))

	feedbackLikeStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#10B981"))

	feedbackDislikeStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("#EF4444"))
)

// dimPrefix is the ANSI escape sequence produced by dimStyle.Render("").
// We use it to detect dim-styled lines for collapsing.
var dimPrefix = dimStyle.Render("")

// labelPrefixes lists the ANSI prefixes for labelled lines we never collapse.
var labelPrefixes = func() [][]byte {
	ps := [][]byte{
		[]byte(assistantLabelStyle.Render("")),
		[]byte(userLabelStyle.Render("")),
		[]byte(dreamLabelStyle.Render("")),
		[]byte(toolLabelStyle.Render("")),
		[]byte(errStyle.Render("")),
		[]byte(cursorStyle.Render("")),
	}
	return ps
}()

// ── dream prompts ───────────────────────────────────────────────────────────

// dreamFirstPrompt is used on cycle 1: orient, plan, then start working.
const dreamFirstPrompt = `You have entered autonomous dream mode. Do NOT wait for user input.

Step 1 — Orient: list the current directory. Read any README, go.mod, or main entry-point file you find.
Step 2 — Plan: state in one short paragraph exactly what you intend to work on this session and why.
Step 3 — Act: start immediately. Use your tools to read, write, and run code.

Rules you must follow every cycle:
- After EVERY file write or shell command, verify the result: read the file back, or check the command output.
- If something fails or looks wrong, diagnose and fix it before moving on.
- Think out loud as you work so your reasoning is visible in the output.`

// dreamCyclePrompt is used on cycles 2+: review history, verify, then continue.
func dreamCyclePrompt(cycle int) string {
	return fmt.Sprintf(`Autonomous dream mode — cycle #%d. Do NOT wait for user input.

Step 1 — Review: look back through our conversation and write a brief bullet list of everything you have done so far.
Step 2 — Verify: actively check that your previous work is correct.
  • Run the project or its tests if they exist (e.g. go build, go test, npm test).
  • Read back every file you created or modified in the last cycle.
  • If a command failed or a file is wrong, fix it now before continuing.
Step 3 — Decide: based on your review, state the single most valuable thing to do next.
Step 4 — Act: do it. After every action, verify the result. Continue until this cycle feels complete.

Be methodical: plan → act → verify → repeat.`, cycle)
}

// dreamPromptForCycle returns the correct prompt for the given 1-based cycle number.
func dreamPromptForCycle(cycle int) string {
	if cycle == 1 {
		return dreamFirstPrompt
	}
	return dreamCyclePrompt(cycle)
}

// ── stream events ───────────────────────────────────────────────────────────

// EventType identifies what kind of progress event the agent is reporting.
type EventType int

const (
	EvChunk      EventType = iota // assistant text chunk (streaming)
	EvToolCall                    // tool being invoked
	EvToolResult                  // result returned from tool
	EvRAGContext                  // RAG context was retrieved and injected
	EvThinking                    // reasoning content chunk (deepseek-reasoner)
	EvDone                        // turn complete
	EvError                       // error occurred
)

// StreamEvent is sent from the agent goroutine to the Bubble Tea model.
type StreamEvent struct {
	Type    EventType
	Content string
	Err     error
	Usage   *openai.Usage
}

type balanceMsg struct {
	balance string
	err     error
}

func fetchBalanceCmd(apiKey string) tea.Cmd {
	return func() tea.Msg {
		req, err := http.NewRequest("GET", "https://api.deepseek.com/user/balance", nil)
		if err != nil {
			return balanceMsg{err: err}
		}
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Accept", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return balanceMsg{err: err}
		}
		defer resp.Body.Close()

		var result struct {
			IsAvailable  bool `json:"is_available"`
			BalanceInfos []struct {
				Currency        string `json:"currency"`
				TotalBalance    string `json:"total_balance"`
				GrantedBalance  string `json:"granted_balance"`
				ToppedUpBalance string `json:"topped_up_balance"`
			} `json:"balance_infos"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			return balanceMsg{err: err}
		}
		if len(result.BalanceInfos) == 0 {
			return balanceMsg{balance: "N/A"}
		}
		b := result.BalanceInfos[0]
		return balanceMsg{balance: fmt.Sprintf("%s %s", b.TotalBalance, b.Currency)}
	}
}

// dreamContinueMsg is fired after the inter-dream pause.
type dreamContinueMsg struct{}

// reflectDoneMsg carries the result of an async reflection call.
type reflectDoneMsg struct {
	lessons []Lesson
	err     error
}

func reflectCmd(agent *Agent, ctx context.Context) tea.Cmd {
	return func() tea.Msg {
		ctx2, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		lessons, err := agent.RunReflection(ctx2)
		return reflectDoneMsg{lessons: lessons, err: err}
	}
}

// ── model ───────────────────────────────────────────────────────────────────

type model struct {
	viewport                viewport.Model
	input                   textinput.Model
	spinner                 spinner.Model
	agent                   *Agent
	currentProfile          *AgentProfile
	settings                *AppSettings
	apiKey                  string
	balance                 string
	lines                   []string // committed display lines
	streamLine              string   // currently-building response line
	streaming               bool
	streamChan              <-chan StreamEvent
	cancelStream            context.CancelFunc
	thinkingBuf             string
	prices                  map[string]priceTickMsg // symbol → latest tick
	sessionPromptTokens     int
	sessionCompletionTokens int
	sessionCalls            int
	dreaming                bool // dream loop is active
	dreamCycle              int  // which dream we're on (1-based)
	dreamMaxCycles          int  // 0 = unlimited; >0 = stop after N cycles
	isDream                 bool // current streaming turn was triggered by dream mode
	slashSel                int  // selected index in full filtered list
	slashOffset             int  // first visible row index in menu
	width                   int
	height                  int
	ready                   bool
	status                  string
	showDim                 bool     // when false, dim/gray lines are collapsed
	cachedCompact           []string // cached collapsed lines

	// Level 1+2 memory fields
	waitingFeedback   bool   // true = showing [+/-] rating prompt after a response
	feedbackLineIdx   int    // index in m.lines of the inline like/dislike button row (-1 = none)
	lastUserPrompt    string // last non-dream user message (for feedback entry)
	lastAssistantResp string // last non-dream assistant response (for feedback entry)
	mouseEnabled      bool   // true = mouse wheel scroll active (disables terminal text selection)

	// Startup display
	weatherData   *weatherMsg // nil until loaded
	weatherFrame  int         // current animation frame index
	newsHeadlines []string    // nil until loaded

	lastBalanceFetch time.Time // throttle — fetch at most once per minute

	// Input history (up/down arrow recall)
	inputHistory []string // sent messages, oldest first
	historyIdx   int      // -1 = not browsing; >=0 = index from end

	suppressNextResult bool // true when last tool call is display-only (set_activity)
	turnHadTools       bool // true if current turn invoked at least one tool
}

// fixedHeight = header(1) + vp borders(2) + status(1) + session info(1) + input(1) + input borders(2)
const fixedHeight = 8

func initialModel(apiKey string, mcpClients []*MCPClient, mcpTools []openai.Tool, rag *RAGIndex, settings *AppSettings, shellCtx string) model {
	ti := textinput.New()
	ti.Placeholder = "Type a request  ·  Ctrl+D dream  ·  Ctrl+C interrupt  ·  /help for commands"
	ti.Focus()
	ti.CharLimit = 4096

	ag := NewAgent(apiKey, mcpClients, mcpTools, rag, shellCtx)
	ag.SetModel(settings.Model)
	ag.SetThinking(settings.Thinking)
	ag.SetThinkingEffort(settings.ThinkingEffort)
	ag.SetHeadless(settings.BrowserHeadless)

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF6B6B"))

	return model{
		input:           ti,
		spinner:         sp,
		agent:           ag,
		currentProfile:  profileDefault,
		settings:        settings,
		apiKey:          apiKey,
		balance:         "fetching...",
		lines:           []string{welcomeLine(settings.Model, mcpClients, rag)},
		status:          "ready",
		showDim:         false,
		feedbackLineIdx: -1,
		historyIdx:      -1,
	}
}

func welcomeLine(model string, mcpClients []*MCPClient, rag *RAGIndex) string {
	parts := []string{model}
	if len(mcpClients) > 0 {
		names := make([]string, len(mcpClients))
		for i, c := range mcpClients {
			names[i] = c.name
		}
		parts = append(parts, strings.Join(names, ", "))
	}
	if rag != nil {
		parts = append(parts, "📚 "+rag.Stats())
	}
	return assistantLabelStyle.Render("tinkerbot") +
		dimStyle.Render(" ⚡ "+strings.Join(parts, " · "))
}

func listenForEvent(ch <-chan StreamEvent) tea.Cmd {
	return func() tea.Msg { return <-ch }
}

// kanbanTaskMsg is sent when a task is created via the Kanban web UI.
type kanbanTaskMsg struct{ task *Task }

// waitForKanbanTask blocks until a task arrives from the web UI queue.
func waitForKanbanTask() tea.Cmd {
	return func() tea.Msg {
		return kanbanTaskMsg{task: <-kanbanTaskQueue}
	}
}

// ── slash menu helpers ──────────────────────────────────────────────────────

func (m model) slashVisible() bool {
	return !m.streaming && strings.HasPrefix(m.input.Value(), "/")
}

func (m model) slashItems() []*SlashCommand {
	return FilterCommands(m.input.Value())
}

const slashMaxVisible = 8

// clampSlashOffset adjusts slashOffset so the selected item is always visible
// and wraps the offset when the selection jumps to the other end of the list.
func (m *model) clampSlashOffset() {
	items := m.slashItems()
	n := len(items)
	if n == 0 {
		m.slashOffset = 0
		return
	}
	// wrap: if selection jumped to first item reset offset; if to last, scroll to end
	if m.slashSel == 0 {
		m.slashOffset = 0
	} else if m.slashSel == n-1 {
		m.slashOffset = n - slashMaxVisible
		if m.slashOffset < 0 {
			m.slashOffset = 0
		}
	} else {
		// scroll down
		if m.slashSel >= m.slashOffset+slashMaxVisible {
			m.slashOffset = m.slashSel - slashMaxVisible + 1
		}
		// scroll up
		if m.slashSel < m.slashOffset {
			m.slashOffset = m.slashSel
		}
	}
}

// menuExtraHeight returns the vertical space the slash menu occupies (0 when hidden).
func (m model) menuExtraHeight() int {
	if !m.slashVisible() {
		return 0
	}
	items := m.slashItems()
	shown := len(items)
	if shown == 0 {
		return 3 // border + "no matches" + border
	}
	if shown > 8 {
		shown = 8
	}
	extra := shown + 2 // items + top/bottom border
	if len(items) > 8 {
		extra++ // "… N more" line
	}
	return extra
}

func dreamPause() tea.Cmd {
	return tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
		return dreamContinueMsg{}
	})
}

// startNextDream advances the dream cycle and kicks off the next agent turn.
// Takes and returns model by value so it composes cleanly inside Update.
func startNextDream(m model) (model, tea.Cmd) {
	m.dreamCycle++
	// Stop if a bounded cycle limit has been reached.
	if m.dreamMaxCycles > 0 && m.dreamCycle > m.dreamMaxCycles {
		m.dreaming = false
		m.lines = append(m.lines, "",
			dimStyle.Render(fmt.Sprintf("  ─── 💭 dream completed %d cycle(s) ───", m.dreamMaxCycles)))
		m.syncViewport()
		return m, nil
	}
	prompt := dreamPromptForCycle(m.dreamCycle)

	label := fmt.Sprintf("  ─── 💭 dream #%d", m.dreamCycle)
	if m.dreamCycle == 1 {
		label += " · orient → plan → act"
	} else {
		label += " · review → verify → continue"
	}
	label += " ───"

	m.lines = append(m.lines, "", dimStyle.Render(label))
	m.isDream = true
	m.streaming = true
	m.status = fmt.Sprintf("dreaming (#%d)...", m.dreamCycle)

	ch := make(chan StreamEvent, 64)
	m.streamChan = ch
	ctx, cancel := context.WithCancel(context.Background())
	m.cancelStream = cancel
	go m.agent.ChatStream(ctx, prompt, ch)
	m.syncViewport()

	return m, listenForEvent(ch)
}

// ── Bubble Tea interface ────────────────────────────────────────────────────

func (m model) Init() tea.Cmd {
	return tea.Batch(
		textinput.Blink,
		m.spinner.Tick,
		fetchBalanceCmd(m.apiKey),
		WaitForPrice(),
		fetchWeatherCmd(),
		fetchNewsCmd(),
		weatherTickCmd(),
		waitForKanbanTask(),
	)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		vpH := m.height - fixedHeight
		if vpH < 3 {
			vpH = 3
		}
		vpW := m.width - 4
		if vpW < 10 {
			vpW = 10
		}
		if !m.ready {
			m.viewport = viewport.New(vpW, vpH)
			m.viewport.SetContent(m.renderContent())
			m.viewport.GotoBottom()
			m.ready = true
		} else {
			atBottom := m.viewport.AtBottom()
			m.viewport.Width = vpW
			m.viewport.Height = vpH
			m.viewport.SetContent(m.renderContent())
			if atBottom {
				m.viewport.GotoBottom()
			}
		}
		m.input.Width = m.width - 6

	case spinner.TickMsg:
		var spCmd tea.Cmd
		m.spinner, spCmd = m.spinner.Update(msg)
		cmds = append(cmds, spCmd)
		if m.streaming {
			m.syncViewport()
		}

	case tea.MouseMsg:
		if m.mouseEnabled {
			var vpCmd tea.Cmd
			m.viewport, vpCmd = m.viewport.Update(msg)
			cmds = append(cmds, vpCmd)
		}

	case tea.KeyMsg:
		// Feedback rating: intercept [+/-] when waiting for a rating and input is empty.
		if m.waitingFeedback && m.input.Value() == "" {
			agentName := profileDefault.Name
			if m.currentProfile != nil {
				agentName = m.currentProfile.Name
			}
			switch msg.String() {
			case "+":
				go AppendFeedback(FeedbackEntry{ //nolint:errcheck
					Timestamp:  time.Now(),
					UserPrompt: m.lastUserPrompt,
					Response:   m.lastAssistantResp,
					Rating:     "good",
					Agent:      agentName,
				})
				m.waitingFeedback = false
				if m.feedbackLineIdx >= 0 && m.feedbackLineIdx < len(m.lines) {
					m.lines[m.feedbackLineIdx] = feedbackLikeStyle.Render("  👍 liked") + dimStyle.Render(" · saved to memory")
				}
				m.feedbackLineIdx = -1
				m.status = "ready"
				m.syncViewport()
				return m, tea.Batch(cmds...)
			case "-":
				go AppendFeedback(FeedbackEntry{ //nolint:errcheck
					Timestamp:  time.Now(),
					UserPrompt: m.lastUserPrompt,
					Response:   m.lastAssistantResp,
					Rating:     "bad",
					Agent:      agentName,
				})
				m.waitingFeedback = false
				if m.feedbackLineIdx >= 0 && m.feedbackLineIdx < len(m.lines) {
					m.lines[m.feedbackLineIdx] = feedbackDislikeStyle.Render("  👎 disliked") + dimStyle.Render(" · saved to memory")
				}
				m.feedbackLineIdx = -1
				m.status = "ready"
				m.syncViewport()
				return m, tea.Batch(cmds...)
			}
			// Any other key: dismiss rating prompt, dim the button line.
			if m.feedbackLineIdx >= 0 && m.feedbackLineIdx < len(m.lines) {
				m.lines[m.feedbackLineIdx] = dimStyle.Render("  ─── skipped rating ───")
			}
			m.feedbackLineIdx = -1
			m.waitingFeedback = false
			m.status = "ready"
		}

		switch msg.Type {
		case tea.KeyCtrlC:
			if m.streaming && m.cancelStream != nil {
				m.cancelStream()
				m.cancelStream = nil
				m.streaming = false
				m.dreaming = false
				m.isDream = false
				m.status = "ready"
				m.lines = append(m.lines, dimStyle.Render("  ─── interrupted ───"))
				m.syncViewport()
			} else {
				return m, tea.Quit
			}

		// ── slash menu: close on Esc ──────────────────────────────────────
		case tea.KeyEsc:
			if m.slashVisible() {
				m.input.SetValue("")
				m.slashSel = 0
				m.slashOffset = 0
				m.syncViewport()
			}

		// ── slash menu / input history: navigate up ──────────────────────
		case tea.KeyUp:
			if m.slashVisible() {
				items := m.slashItems()
				if len(items) > 0 {
					m.slashSel = (m.slashSel - 1 + len(items)) % len(items)
					m.clampSlashOffset()
				}
				break
			}
			if !m.streaming && len(m.inputHistory) > 0 {
				if m.historyIdx < len(m.inputHistory)-1 {
					m.historyIdx++
					m.input.SetValue(m.inputHistory[len(m.inputHistory)-1-m.historyIdx])
					m.input.CursorEnd()
					m.syncViewport()
				}
				break
			}
			m.viewport.HalfViewUp()

		// ── slash menu / input history: navigate down ─────────────────────
		case tea.KeyDown:
			if m.slashVisible() {
				items := m.slashItems()
				if len(items) > 0 {
					m.slashSel = (m.slashSel + 1) % len(items)
					m.clampSlashOffset()
				}
				break
			}
			if !m.streaming && m.historyIdx >= 0 {
				m.historyIdx--
				if m.historyIdx < 0 {
					m.input.SetValue("")
				} else {
					m.input.SetValue(m.inputHistory[len(m.inputHistory)-1-m.historyIdx])
					m.input.CursorEnd()
				}
				m.syncViewport()
				break
			}
			m.viewport.HalfViewDown()

		// ── Tab: autocomplete selected command ────────────────────────────
		case tea.KeyTab:
			if m.slashVisible() {
				items := m.slashItems()
				if len(items) > 0 && m.slashSel < len(items) {
					m.input.SetValue(items[m.slashSel].Command)
					m.input.CursorEnd()
					m.slashSel = 0
					m.slashOffset = 0
					m.syncViewport()
				}
			}

		case tea.KeyPgUp:
			if !m.slashVisible() {
				m.viewport.HalfViewUp()
			}

		case tea.KeyPgDown:
			if !m.slashVisible() {
				m.viewport.HalfViewDown()
			}

		case tea.KeyCtrlD:
			if !m.streaming {
				if !m.dreaming {
					m.dreaming = true
					m.dreamCycle = 0
					m.dreamMaxCycles = 0
					var cmd tea.Cmd
					m, cmd = startNextDream(m)
					cmds = append(cmds, cmd)
				} else {
					m.dreaming = false
					m.lines = append(m.lines, "", dimStyle.Render("  ─── 💭 dream mode ended ───"))
					m.syncViewport()
				}
			}

		// ── Ctrl+L: deep expert re-run of last message ──────────────────────
		case tea.KeyCtrlL:
			if !m.streaming && m.lastUserPrompt != "" {
				label := m.lastUserPrompt
				if runes := []rune(label); len(runes) > 64 {
					label = string(runes[:64]) + "…"
				}
				deepPrompt := m.lastUserPrompt + "\n\n" +
					"---\n" +
					"[Deep expert mode]\n" +
					"Think step-by-step through the full problem before answering.\n" +
					"• Deliver the most comprehensive, expert-level response possible\n" +
					"• Surface edge cases, caveats, and best practices a senior engineer would flag\n" +
					"• Be specific and concrete — use code, examples, and clear structure\n" +
					"• This is your best and final answer. Make it exceptional."
				m.lines = append(m.lines, "",
					skillLabelStyle.Render("⚡ Deep run: ")+dimStyle.Render(label))
				m.isDream = false
				m.streaming = true
				m.status = "thinking deeply…"
				ch := make(chan StreamEvent, 64)
				m.streamChan = ch
				ctx, cancel := context.WithCancel(context.Background())
				m.cancelStream = cancel
				go m.agent.ChatStream(ctx, deepPrompt, ch)
				m.syncViewport()
				cmds = append(cmds, listenForEvent(ch))
			}

		// ── Ctrl+O: toggle dim/gray lines ──────────────────────────────────
		case tea.KeyCtrlO:
			m.showDim = !m.showDim
			m.syncViewport()

		// ── Enter: execute command or send message ────────────────────────
		case tea.KeyEnter:
			if m.streaming {
				break
			}

			// If slash menu is open, pick the selected item
			if m.slashVisible() {
				items := m.slashItems()
				if len(items) > 0 && m.slashSel < len(items) {
					v := items[m.slashSel].Command
					m.input.SetValue("")
					m.slashSel = 0
					m.syncViewport()
					m = m.execSlashCommand(v, &cmds)
					break
				}
			}

			v := strings.TrimSpace(m.input.Value())
			if v == "" {
				break
			}
			m.input.SetValue("")
			m.slashSel = 0

			if strings.HasPrefix(v, "/") {
				m = m.execSlashCommand(v, &cmds)
				break
			}

			// Normal chat message
			if m.dreaming {
				m.dreaming = false
				m.lines = append(m.lines, "", dimStyle.Render("  ─── 💭 dream mode ended ───"))
			}

			// Auto-detect corrections before updating lastUserPrompt.
			if m.lastAssistantResp != "" {
				lower := strings.ToLower(v)
				for _, pfx := range []string{"no,", "no ", "actually", "wrong,", "incorrect", "that's wrong", "not quite", "that is wrong"} {
					if strings.HasPrefix(lower, pfx) {
						agentName := profileDefault.Name
						if m.currentProfile != nil {
							agentName = m.currentProfile.Name
						}
						go AppendFeedback(FeedbackEntry{ //nolint:errcheck
							Timestamp:  time.Now(),
							UserPrompt: m.lastUserPrompt,
							Response:   m.lastAssistantResp,
							Rating:     "bad",
							Correction: v,
							Agent:      agentName,
						})
						break
					}
				}
			}
			m.lastUserPrompt = v
			m.waitingFeedback = false
			m.turnHadTools = false
			// Record in history (skip duplicates of the immediately previous entry).
			if len(m.inputHistory) == 0 || m.inputHistory[len(m.inputHistory)-1] != v {
				m.inputHistory = append(m.inputHistory, v)
				if len(m.inputHistory) > 100 {
					m.inputHistory = m.inputHistory[1:]
				}
			}
			m.historyIdx = -1

			m.lines = append(m.lines, "", userLabelStyle.Render("You: ")+v)
			m.isDream = false
			m.streaming = true
			m.status = "thinking..."
			ch := make(chan StreamEvent, 64)
			m.streamChan = ch
			ctx, cancel := context.WithCancel(context.Background())
			m.cancelStream = cancel
			go m.agent.ChatStream(ctx, v, ch)
			m.syncViewport()
			cmds = append(cmds, listenForEvent(ch))

		default:
			prev := m.input.Value()
			var tiCmd tea.Cmd
			m.input, tiCmd = m.input.Update(msg)
			cmds = append(cmds, tiCmd)
			// Reset selection and scroll when the filter text changes
			if m.input.Value() != prev {
				m.slashSel = 0
				m.slashOffset = 0
				m.syncViewport()
			}
		}

	case kanbanTaskMsg:
		// Always re-subscribe so the next task is also caught.
		cmds = append(cmds, waitForKanbanTask())
		if !m.streaming {
			t := msg.task
			prompt := fmt.Sprintf(
				"[Kanban Task %s] %s\n\n%s\n\n"+
					"Work on this task now. When done:\n"+
					"1. Call kanban_add_comment with task_id=%q and a detailed comment — "+
					"include every file you changed (full paths), commands you ran, and any important decisions.\n"+
					"2. Call kanban_move_task to move the task to done.\n"+
					"3. Call set_activity to clear your status.",
				t.ID, t.Title, t.Description, t.ID)
			m.lines = append(m.lines,
				"",
				skillLabelStyle.Render("📋 Kanban · ")+dimStyle.Render(fmt.Sprintf("[%s] %s", t.ID, t.Title)),
			)
			m.lastUserPrompt = prompt
			m.waitingFeedback = false
			m.isDream = false
			m.streaming = true
			m.status = fmt.Sprintf("working on task %s...", t.ID)
			ch := make(chan StreamEvent, 64)
			m.streamChan = ch
			ctx, cancel := context.WithCancel(context.Background())
			m.cancelStream = cancel
			go m.agent.ChatStream(ctx, prompt, ch)
			m.syncViewport()
			cmds = append(cmds, listenForEvent(ch))
		}
		// If streaming, the task stays buffered in kanbanTaskQueue and will be
		// picked up by the next waitForKanbanTask() call after streaming ends.

	case dreamContinueMsg:
		if m.dreaming && !m.streaming {
			var cmd tea.Cmd
			m, cmd = startNextDream(m)
			cmds = append(cmds, cmd)
		}

	case priceTickMsg:
		if msg.Symbol != "" {
			if m.prices == nil {
				m.prices = make(map[string]priceTickMsg)
			}
			m.prices[msg.Symbol] = msg
			m.syncViewport()
		}
		cmds = append(cmds, WaitForPrice())

	case balanceMsg:
		if msg.err != nil {
			m.balance = "err"
		} else {
			m.balance = msg.balance
		}
		m.syncViewport()

	case weatherMsg:
		if msg.err == nil {
			m.weatherData = &msg
		}
		cmds = append(cmds, scheduleWeatherRefresh())
		m.syncViewport()

	case weatherRefreshMsg:
		cmds = append(cmds, fetchWeatherCmd())

	case newsMsg:
		if msg.err == nil {
			m.newsHeadlines = msg.headlines
		}
		m.syncViewport()

	case weatherTickMsg:
		if m.weatherData != nil {
			m.weatherFrame++
		}
		m.syncViewport()
		cmds = append(cmds, weatherTickCmd())

	case reflectDoneMsg:
		if !m.streaming {
			break // already cancelled by Ctrl+C
		}
		m.streaming = false
		m.cancelStream = nil
		if msg.err != nil {
			m.lines = append(m.lines, errStyle.Render("  reflect error: "+msg.err.Error()))
		} else if len(msg.lessons) == 0 {
			m.lines = append(m.lines, dimStyle.Render("  ─── nothing new to remember from this session ───"))
		} else {
			saved := 0
			for _, l := range msg.lessons {
				if AppendLesson(l) == nil {
					saved++
				}
			}
			m.lines = append(m.lines,
				skillLabelStyle.Render("🧠 Reflection: ")+
					dimStyle.Render(fmt.Sprintf("saved %d lesson(s) to memory/", saved)))
			for _, l := range msg.lessons {
				m.lines = append(m.lines,
					dimStyle.Render(fmt.Sprintf("  [%-10s] %s", l.Type, l.Content)))
			}
		}
		m.status = "ready"
		m.syncViewport()

	case StreamEvent:
		switch msg.Type {
		case EvThinking:
			m.thinkingBuf += msg.Content
			m.status = fmt.Sprintf("reasoning (%d chars)...", len(m.thinkingBuf))
			m.syncViewport()
			cmds = append(cmds, listenForEvent(m.streamChan))

		case EvChunk:
			if m.thinkingBuf != "" {
				m.lines = append(m.lines, thinkingStyle.Render(fmt.Sprintf("  💭 %d chars of reasoning", len(m.thinkingBuf))))
				m.thinkingBuf = ""
				m.status = "thinking..."
			}
			m.streamLine += msg.Content
			m.syncViewport()
			cmds = append(cmds, listenForEvent(m.streamChan))

		case EvRAGContext:
			m.lines = append(m.lines, dimStyle.Render("  📚 "+msg.Content))
			m.syncViewport()
			cmds = append(cmds, listenForEvent(m.streamChan))

		case EvToolCall:
			m.commitStreamLine()
			m.turnHadTools = true
			m.suppressNextResult = strings.HasPrefix(msg.Content, "set_activity(")
			m.lines = append(m.lines, toolLabelStyle.Render("  ⚙ ")+dimStyle.Render(msg.Content))
			m.status = "running tool..."
			m.syncViewport()
			cmds = append(cmds, listenForEvent(m.streamChan))

		case EvToolResult:
			suppress := m.suppressNextResult
			m.suppressNextResult = false
			content := msg.Content
			if suppress {
				// set_activity result is for the Kanban board only — don't pollute the chat.
				m.syncViewport()
				cmds = append(cmds, listenForEvent(m.streamChan))
				break
			}
			if isDiffOutput(content) {
				// Diff output has its own ANSI coloring and box drawing - render
				// it directly without dim wrapper or aggressive truncation.
				lines := strings.Split(content, "\n")
				const maxDiffLines = 60
				if len(lines) > maxDiffLines {
					extra := len(lines) - maxDiffLines
					lines = lines[:maxDiffLines]
					lines = append(lines,
						dimStyle.Render(fmt.Sprintf("  \u2516 \u2026 %d more line(s) \u2026 \u2516", extra)))
				}
				for _, l := range lines {
					m.lines = append(m.lines, "  "+l)
				}
			} else {
				m.lines = append(m.lines, dimStyle.Render(indentResult(content)))
			}
			m.syncViewport()
			cmds = append(cmds, listenForEvent(m.streamChan))

		case EvDone:
			if m.thinkingBuf != "" {
				m.lines = append(m.lines, thinkingStyle.Render(fmt.Sprintf("  💭 %d chars of reasoning", len(m.thinkingBuf))))
				m.thinkingBuf = ""
			}
			wasDream := m.isDream
			m.commitStreamLine()
			m.isDream = false
			m.streaming = false
			if msg.Usage != nil {
				m.sessionPromptTokens += msg.Usage.PromptTokens
				m.sessionCompletionTokens += msg.Usage.CompletionTokens
				m.sessionCalls++
				if time.Since(m.lastBalanceFetch) > time.Minute {
					m.lastBalanceFetch = time.Now()
					cmds = append(cmds, fetchBalanceCmd(m.apiKey))
				}
			}
			if m.dreaming {
				m.status = "💭 pausing..."
				m.syncViewport()
				cmds = append(cmds, dreamPause())
			} else {
				// Offer feedback rating only after substantive responses
				// (tool use or response longer than 80 chars), not trivial replies.
				substantive := m.turnHadTools || len([]rune(m.lastAssistantResp)) > 80
				if !wasDream && m.sessionCalls > 0 && substantive {
					m.waitingFeedback = true
					m.feedbackLineIdx = len(m.lines)
					m.lines = append(m.lines,
						feedbackBtnStyle.Render("  [ 👍 + ] like")+
							dimStyle.Render("   ")+
							feedbackBtnStyle.Render("[ 👎 - ] dislike")+
							dimStyle.Render("   [any key] skip"),
					)
					m.status = "ready"
				} else {
					m.status = "ready"
				}
				m.syncViewport()
				// Re-subscribe so any queued kanban task is picked up now that
				// we are idle again.
				cmds = append(cmds, waitForKanbanTask())
			}

		case EvError:
			m.commitStreamLine()
			m.lines = append(m.lines, errStyle.Render("  error: "+msg.Err.Error()))
			m.isDream = false
			m.dreaming = false
			m.streaming = false
			m.status = "ready"
			m.syncViewport()
		}
	}

	return m, tea.Batch(cmds...)
}

// ── rendering helpers ───────────────────────────────────────────────────────

func (m *model) commitStreamLine() {
	if m.streamLine == "" {
		return
	}
	if !m.isDream {
		m.lastAssistantResp = m.streamLine
	}
	var prefix string
	if m.isDream {
		prefix = dreamLabelStyle.Render(fmt.Sprintf("💭 #%d: ", m.dreamCycle))
	} else {
		prefix = assistantLabelStyle.Render("Assistant: ")
	}
	m.lines = append(m.lines, prefix+m.streamLine)
	m.streamLine = ""
}

func (m *model) syncViewport() {
	if !m.ready {
		return
	}
	// Cap display lines to prevent unbounded memory growth in long sessions.
	const maxDisplayLines = 3000
	const keepDisplayLines = 2500
	if len(m.lines) > maxDisplayLines {
		m.lines = m.lines[len(m.lines)-keepDisplayLines:]
	}
	// Shrink viewport when the slash menu is occupying vertical space.
	vpH := m.height - fixedHeight - m.menuExtraHeight()
	if vpH < 3 {
		vpH = 3
	}
	m.viewport.Height = vpH
	atBottom := m.viewport.AtBottom()
	m.viewport.SetContent(m.renderContent())
	if atBottom {
		m.viewport.GotoBottom()
	}
}

func (m model) renderContent() string {
	// Collapse dim/gray lines when showDim is false.
	if !m.showDim {
		var compact []string
		dimRun := 0
	loop:
		for _, line := range m.lines {
			if line == "" {
				dimRun++
				continue
			}
			// Lines starting with a label prefix are never collapsed.
			for _, pfx := range labelPrefixes {
				if len(line) >= len(pfx) && line[:len(pfx)] == string(pfx) {
					if dimRun > 0 {
						compact = append(compact, dimStyle.Render(fmt.Sprintf("  \u2014 %d gray line(s) \u2014", dimRun)))
						dimRun = 0
					}
					compact = append(compact, line)
					continue loop
				}
			}
			// Lines starting with the dim prefix are collapsible.
			if len(line) >= len(dimPrefix) && line[:len(dimPrefix)] == dimPrefix {
				dimRun++
				continue
			}
			// Any other line: flush dim run and keep.
			if dimRun > 0 {
				compact = append(compact, dimStyle.Render(fmt.Sprintf("  \u2014 %d gray line(s) \u2014", dimRun)))
				dimRun = 0
			}
			compact = append(compact, line)
		}
		if dimRun > 0 {
			compact = append(compact, dimStyle.Render(fmt.Sprintf("  \u2014 %d gray line(s) \u2014", dimRun)))
		}
		m.cachedCompact = compact
	}
	var lines []string
	if !m.showDim && len(m.cachedCompact) > 0 {
		lines = make([]string, len(m.cachedCompact))
		copy(lines, m.cachedCompact)
	} else {
		lines = make([]string, len(m.lines))
		copy(lines, m.lines)
	}

	if m.streamLine != "" {
		var prefix string
		if m.isDream {
			prefix = dreamLabelStyle.Render(fmt.Sprintf("💭 #%d: ", m.dreamCycle))
		} else {
			prefix = assistantLabelStyle.Render("Assistant: ")
		}
		lines = append(lines, prefix+m.streamLine+" "+m.spinner.View())
	} else if m.streaming {
		if m.isDream {
			lines = append(lines, dreamLabelStyle.Render("💭 ")+m.spinner.View())
		} else {
			lines = append(lines, m.spinner.View())
		}
	}

	// Prepend weather and news startup blocks (always visible, outside dim collapsing).
	var prefix []string
	if m.weatherData != nil {
		prefix = append(prefix, buildWeatherBlock(*m.weatherData, m.weatherFrame)...)
		prefix = append(prefix, "")
	}
	if len(m.newsHeadlines) > 0 {
		prefix = append(prefix, buildNewsBlock(m.newsHeadlines)...)
		prefix = append(prefix, "")
	}
	if len(prefix) > 0 {
		lines = append(prefix, lines...)
	}

	return strings.Join(lines, "\n")
}

func (m model) View() string {
	if !m.ready {
		return "Loading..."
	}

	var header string
	if m.dreaming || m.isDream {
		header = dreamHeaderStyle.Render("💭 tinkerbot — Dream Mode")
	} else {
		p := m.currentProfile
		if p == nil {
			p = profileDefault
		}
		modelTag := "V4 Flash"
		if m.settings != nil && m.settings.Model == "deepseek-v4-pro" {
			modelTag = "V4 Pro"
		}
		if m.settings != nil && m.settings.Thinking {
			modelTag += " 💭 " + m.settings.ThinkingEffort
		}
		header = headerStyle.Render(fmt.Sprintf("%s tinkerbot  ·  %s  ·  %s", p.Emoji, p.DisplayName, modelTag))
	}

	vp := vpBorderStyle.
		Width(m.width - 2).
		Render(m.viewport.View())

	var stat string
	switch {
	case m.streaming && m.isDream:
		stat = dreamStatusStyle.Render("💭 " + m.status)
	case m.streaming:
		stat = m.spinner.View() + " " + statusBusyStyle.Render(m.status)
	case m.dreaming:
		stat = dreamStatusStyle.Render("💭 dream pause... (Ctrl+D to stop)")
	case m.waitingFeedback:
		stat = statusOkStyle.Render("○ ready  ·  rate response above: [+] like  [-] dislike  [any key] skip")
	default:
		stat = statusOkStyle.Render("○ ready · Ctrl+D dream · Ctrl+L deepen · PgUp/PgDn scroll · Ctrl+C quit")
	}

	var inputStyle lipgloss.Style
	switch {
	case m.slashVisible():
		inputStyle = slashBorderStyle // purple when menu open
	case m.dreaming || m.isDream:
		inputStyle = inputBorderDream
	case m.streaming:
		inputStyle = inputBorderIdle
	default:
		inputStyle = inputBorderActive
	}
	inputBox := inputStyle.Width(m.width - 2).Render(m.input.View())

	sessionInfo := m.sessionInfoLine()

	if m.slashVisible() {
		menu := renderSlashMenu(m.slashItems(), m.slashSel, m.slashOffset, m.width)
		return lipgloss.JoinVertical(lipgloss.Left, header, vp, stat, sessionInfo, menu, inputBox)
	}
	return lipgloss.JoinVertical(lipgloss.Left, header, vp, stat, sessionInfo, inputBox)
}

func (m model) sessionInfoLine() string {
	promptK := float64(m.sessionPromptTokens) / 1000
	completionK := float64(m.sessionCompletionTokens) / 1000
	// Pricing: Flash $0.14/M in · $0.28/M out · Pro $0.435/M in · $0.87/M out
	inPrice, outPrice := 0.14, 0.28
	if m.settings != nil && m.settings.Model == "deepseek-v4-pro" {
		inPrice, outPrice = 0.435, 0.87
	}
	cost := float64(m.sessionPromptTokens)*inPrice/1_000_000 +
		float64(m.sessionCompletionTokens)*outPrice/1_000_000
	msgs := 0
	if m.agent != nil {
		msgs = len(m.agent.messages)
	}
	modelName := "deepseek-v4-flash"
	if m.settings != nil && m.settings.Model != "" {
		modelName = m.settings.Model
	}
	pricePart := ""
	for _, sym := range []string{"BTCUSDT", "ETHUSDT"} {
		if t, ok := m.prices[sym]; ok {
			label := strings.TrimSuffix(sym, "USDT")
			pricePart += fmt.Sprintf("  %s $%s %s |", label, t.Price, t.Change)
		}
	}
	if pricePart == "" {
		pricePart = "  prices connecting... |"
	}

	info := fmt.Sprintf("%s  balance: %s  |  ↑%.1fk in  ↓%.1fk out  $%.5f est  |  %d turns  %d ctx  |  %s",
		pricePart, m.balance, promptK, completionK, cost, m.sessionCalls, msgs, modelName)
	return sessionInfoStyle.Render(info)
}

// execSlashCommand executes a slash command string and returns the updated model.
func (m model) execSlashCommand(v string, cmds *[]tea.Cmd) model {
	parts := strings.Fields(v)
	if len(parts) == 0 {
		return m
	}

	switch {
	case v == "/mcps":
		m.lines = append(append(m.lines, ""), m.mcpsLines()...)
		m.syncViewport()

	case v == "/agents":
		m.lines = append(append(m.lines, ""), agentListLines()...)
		m.syncViewport()

	case strings.HasPrefix(v, "/agent"):
		if len(parts) < 2 {
			m.lines = append(m.lines, "",
				dimStyle.Render("  Usage: /agent <name>  ·  type /agents to list all"))
		} else {
			name := parts[1]
			if p, ok := GetProfile(name); ok {
				m.agent.SwitchProfile(p)
				m.currentProfile = p
				m.dreaming = false
				m.lines = append(m.lines, "",
					dimStyle.Render(fmt.Sprintf("  ─── switched to %s %s ───", p.Emoji, p.DisplayName)),
					dimStyle.Render("  Conversation history cleared."),
				)
			} else {
				m.lines = append(m.lines, "",
					errStyle.Render(fmt.Sprintf("  Unknown agent %q — type /agents to list available.", name)))
			}
		}
		m.syncViewport()

	case v == "/mouse":
		if m.mouseEnabled {
			m.mouseEnabled = false
			*cmds = append(*cmds, tea.DisableMouse)
			m.lines = append(m.lines, "", dimStyle.Render("  Mouse scroll OFF — you can now select and copy text. Use PgUp/PgDn to scroll."))
		} else {
			m.mouseEnabled = true
			*cmds = append(*cmds, tea.EnableMouseCellMotion)
			m.lines = append(m.lines, "", dimStyle.Render("  Mouse scroll ON — wheel scrolls chat. Type /mouse again to enable text selection."))
		}
		m.syncViewport()

	case v == "/dream" || strings.HasPrefix(v, "/dream "):
		if !m.streaming {
			if !m.dreaming {
				m.dreaming = true
				m.dreamCycle = 0
				m.dreamMaxCycles = 0
				if len(parts) >= 2 {
					fmt.Sscanf(parts[1], "%d", &m.dreamMaxCycles)
				}
				var cmd tea.Cmd
				m, cmd = startNextDream(m)
				*cmds = append(*cmds, cmd)
			} else {
				m.dreaming = false
				m.lines = append(m.lines, "", dimStyle.Render("  ─── 💭 dream mode ended ───"))
				m.syncViewport()
			}
		}

	case strings.HasPrefix(v, "/screenshot"), strings.HasPrefix(v, "/readpage"):
		if len(parts) < 2 {
			m.lines = append(m.lines, "",
				errStyle.Render("  Usage: /readpage <url>"))
		} else {
			url := parts[1]
			m.lines = append(m.lines, "",
				toolLabelStyle.Render("  🌐 Fetching page: ")+dimStyle.Render(url))
			m.syncViewport()
			result := fetchPageText(url)
			for _, line := range strings.Split(result, "\n") {
				m.lines = append(m.lines, dimStyle.Render("  "+line))
			}
		}
		m.syncViewport()

	case v == "/lofi":
		track := RandomLofi()
		if err := openInBrowser(track.URL); err != nil {
			m.lines = append(m.lines, "",
				errStyle.Render("  Failed to open browser: "+err.Error()))
		} else {
			m.lines = append(m.lines, "",
				skillLabelStyle.Render("🎵 Lofi: ")+track.Title,
				dimStyle.Render("  "+track.URL),
			)
		}
		m.syncViewport()

	case v == "/skills":
		m.lines = append(append(m.lines, ""), skillListLines()...)
		m.syncViewport()

	case strings.HasPrefix(v, "/skill"):
		if len(parts) < 2 {
			m.lines = append(m.lines, "",
				errStyle.Render("  Usage: /skill <name> [args]  ·  type /skills to list all"))
			m.syncViewport()
		} else {
			name := parts[1]
			args := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(v, "/skill"), " "+name))
			if sk, ok := GetSkill(name); ok {
				// Substitute {{args}} placeholder, or append args as context if no placeholder.
				prompt := sk.Prompt
				if strings.Contains(prompt, "{{args}}") {
					prompt = strings.ReplaceAll(prompt, "{{args}}", args)
				} else if args != "" {
					prompt = prompt + "\n\nContext: " + args
				}
				label := sk.Name
				if args != "" {
					label += dimStyle.Render("  "+args)
				}
				m.lines = append(m.lines, "",
					skillLabelStyle.Render("⚡ Skill: ")+label+dimStyle.Render("  — "+sk.Desc))
				m.isDream = false
				m.streaming = true
				m.status = "running skill..."
				ch := make(chan StreamEvent, 64)
				m.streamChan = ch
				ctx, cancel := context.WithCancel(context.Background())
				m.cancelStream = cancel
				go m.agent.ChatStream(ctx, prompt, ch)
				m.syncViewport()
				*cmds = append(*cmds, listenForEvent(ch))
			} else {
				m.lines = append(m.lines, "",
					errStyle.Render(fmt.Sprintf("  Unknown skill %q — type /skills to list available.", name)))
				m.syncViewport()
			}
		}

	case v == "/copy":
		if m.lastAssistantResp == "" {
			m.lines = append(m.lines, dimStyle.Render("  nothing to copy yet"))
		} else if err := copyToClipboard(m.lastAssistantResp); err != nil {
			m.lines = append(m.lines, errStyle.Render("  copy failed: "+err.Error()))
		} else {
			preview := m.lastAssistantResp
			if len([]rune(preview)) > 60 {
				preview = string([]rune(preview)[:60]) + "…"
			}
			m.lines = append(m.lines, dimStyle.Render("  📋 copied to clipboard: "+preview))
		}
		m.syncViewport()

	case v == "/export":
		filename := "conversation_" + time.Now().Format("2006-01-02_15-04-05") + ".md"
		if err := exportConversation(m.lines, filename); err != nil {
			m.lines = append(m.lines, errStyle.Render("  export failed: "+err.Error()))
		} else {
			m.lines = append(m.lines, dimStyle.Render("  💾 conversation exported → "+filename))
		}
		m.syncViewport()

	case v == "/reflect":
		if m.streaming {
			m.lines = append(m.lines, errStyle.Render("  Cannot reflect while streaming."))
		} else if m.sessionCalls < 2 {
			m.lines = append(m.lines, dimStyle.Render("  ─── need at least 2 exchanges before reflecting ───"))
		} else {
			m.lines = append(m.lines, "", dimStyle.Render("  ─── 🧠 reflecting on session... ───"))
			m.status = "reflecting..."
			m.streaming = true
			ctx, cancel := context.WithCancel(context.Background())
			m.cancelStream = cancel
			*cmds = append(*cmds, reflectCmd(m.agent, ctx))
		}
		m.syncViewport()

	case v == "/memory":
		m.lines = append(append(m.lines, ""), memoryLines()...)
		m.syncViewport()

	case v == "/memory clear":
		if err := ClearMemory(); err != nil {
			m.lines = append(m.lines, errStyle.Render("  memory clear failed: "+err.Error()))
		} else {
			m.lines = append(m.lines, "",
				dimStyle.Render("  ─── memory cleared — lessons and feedback wiped ───"))
		}
		m.syncViewport()

	case v == "/clear":
		m.agent.SwitchProfile(m.currentProfile) // reset history, keep current profile
		m.dreaming = false
		m.sessionPromptTokens = 0
		m.sessionCompletionTokens = 0
		m.sessionCalls = 0
		m.lastBalanceFetch = time.Time{}
		m.lines = append(m.lines, "",
			dimStyle.Render("  ─── conversation cleared ───"),
		)
		m.syncViewport()

	case v == "/kanban clear-done":
		if kanbanStore == nil {
			m.lines = append(m.lines, errStyle.Render("  error: kanban not available"))
		} else {
			done := kanbanStore.ListTasks(statusDone)
			for _, t := range done {
				_ = kanbanStore.DeleteTask(t.ID)
			}
			_ = kanbanStore.Flush()
			m.lines = append(m.lines, "",
				dimStyle.Render(fmt.Sprintf("  ─── cleared %d done task(s) ───", len(done))))
		}
		m.syncViewport()

	case v == "/kanban":
		url := "http://localhost" + kanbanPort + "/kanban/"
		m.lines = append(m.lines, "", dimStyle.Render("  Kanban board: "+url))
		if err := openInBrowser(url); err != nil {
			m.lines = append(m.lines, errStyle.Render("  Failed to open browser: "+err.Error()))
		}
		m.syncViewport()

	case v == "/help":
		m.lines = append(append(m.lines, ""), helpLines()...)
		m.syncViewport()

	case v == "/settings":
		caps, _ := loadCachedCaps()
		m.lines = append(append(m.lines, ""), settingsLines(m.settings, caps)...)
		m.syncViewport()

	case strings.HasPrefix(v, "/settings os "):
		newOS := strings.TrimPrefix(v, "/settings os ")
		newOS = strings.TrimSpace(strings.ToLower(newOS))
		if newOS != "windows" && newOS != "linux" {
			m.lines = append(m.lines, "",
				errStyle.Render("  Usage: /settings os windows  OR  /settings os linux"))
		} else {
			m.settings.OS = newOS
			_ = SaveSettings(m.settings)
			caps := ForceProbeShellCaps(m.settings)
			shellCtx := BuildShellContext(caps)
			m.agent.UpdateShellContext(shellCtx)
			m.lines = append(append(m.lines, ""),
				dimStyle.Render(fmt.Sprintf("  ─── OS set to %s · re-probed %d commands ───", newOS, len(caps.Available)+len(caps.Unavailable))),
			)
			m.lines = append(m.lines, settingsLines(m.settings, caps)...)
		}
		m.syncViewport()

	case strings.HasPrefix(v, "/model"):
		if len(parts) < 2 {
			m.lines = append(m.lines, "",
				errStyle.Render("  Usage: /model deepseek-v4-flash  OR  /model deepseek-v4-pro"))
		} else {
			name := parts[1]
			labels := map[string]string{
				"deepseek-v4-flash": "Flash · fast & cheap",
				"deepseek-v4-pro":   "Pro · more capable",
			}
			if lbl, ok := labels[name]; ok {
				m.settings.Model = name
				_ = SaveSettings(m.settings)
				m.agent.SetModel(name)
				m.lines = append(m.lines, "",
					dimStyle.Render(fmt.Sprintf("  ─── model: %s (%s) ───", name, lbl)))
			} else {
				m.lines = append(m.lines, "",
					errStyle.Render("  Unknown model — available: deepseek-v4-flash, deepseek-v4-pro"))
			}
		}
		m.syncViewport()

	case strings.HasPrefix(v, "/thinking"):
		if len(parts) >= 2 && (parts[1] == "low" || parts[1] == "medium" || parts[1] == "high") {
			// /thinking low|medium|high — set effort level and enable
			effort := parts[1]
			m.settings.Thinking = true
			m.settings.ThinkingEffort = effort
			_ = SaveSettings(m.settings)
			m.agent.SetThinking(true)
			m.agent.SetThinkingEffort(effort)
			m.lines = append(m.lines, "",
				dimStyle.Render(fmt.Sprintf("  ─── thinking on · effort: %s ───", effort)))
		} else {
			// /thinking — toggle on/off
			m.settings.Thinking = !m.settings.Thinking
			_ = SaveSettings(m.settings)
			m.agent.SetThinking(m.settings.Thinking)
			state := "off"
			if m.settings.Thinking {
				state = fmt.Sprintf("on · effort: %s", m.settings.ThinkingEffort)
			}
			m.lines = append(m.lines, "",
				dimStyle.Render(fmt.Sprintf("  ─── thinking: %s ───", state)))
		}
		m.syncViewport()

	case v == "/settings probe":
		caps := ForceProbeShellCaps(m.settings)
		shellCtx := BuildShellContext(caps)
		m.agent.UpdateShellContext(shellCtx)
		m.lines = append(append(m.lines, ""),
			dimStyle.Render(fmt.Sprintf("  ─── shell probe complete: %d available, %d unavailable ───",
				len(caps.Available), len(caps.Unavailable))),
		)
		m.lines = append(m.lines, settingsLines(m.settings, caps)...)
		m.syncViewport()

	default:
		m.lines = append(m.lines, "",
			errStyle.Render(fmt.Sprintf("  Unknown command %q — type / to see all commands.", v)))
		m.syncViewport()
	}
	return m
}

// skillListLines renders the /skills list as display lines.
func skillListLines() []string {
	lines := []string{
		dimStyle.Render("  ─── available skills ───"),
		"",
	}
	for _, s := range allSkills {
		src := ""
		if s.Source != "" && s.Source != "built-in" {
			src = dimStyle.Render("  (custom)")
		}
		bullet := fmt.Sprintf("  %-18s", s.Name)
		lines = append(lines,
			skillLabelStyle.Render(bullet)+dimStyle.Render(s.Desc)+src,
		)
	}
	lines = append(lines, "",
		dimStyle.Render("  Usage: /skill <name> [args]   e.g. /skill code-review  or  /skill explain cmd/agent.go"),
		dimStyle.Render("  Custom skills: drop a .md file into skills/ directory"),
	)
	return lines
}

// agentListLines renders the /agents list as display lines.
func agentListLines() []string {
	lines := []string{
		dimStyle.Render("  ─── available agents ───"),
		"",
	}
	for _, p := range allProfiles {
		bullet := fmt.Sprintf("  %-12s %s  %s", p.Name, p.Emoji, p.DisplayName)
		lines = append(lines,
			assistantLabelStyle.Render(bullet)+
				dimStyle.Render("  — "+p.Description),
		)
	}
	lines = append(lines, "",
		dimStyle.Render("  Usage: /agent <name>   e.g. /agent go"),
	)
	return lines
}

// mcpsLines renders the /mcps listing of MCP servers, their tools, and cache status.
func (m model) mcpsLines() []string {
	// Collect all tools from the agent.
	allTools := m.agent.allTools()
	mcpClients := m.agent.mcpClients
	lines := []string{
		dimStyle.Render("  ─── MCP servers ───"),
		"",
	}

	if len(allTools) == 0 && len(mcpClients) == 0 {
		lines = append(lines, dimStyle.Render("  No MCP servers loaded."))
		return lines
	}

	// Group tools by server prefix.
	serverTools := make(map[string][]string)
	for _, t := range allTools {
		if t.Function == nil {
			continue
		}
		parts := strings.SplitN(t.Function.Name, "__", 2)
		server := parts[0]
		toolName := t.Function.Name
		if len(parts) > 1 {
			toolName = parts[1]
		}
		serverTools[server] = append(serverTools[server], toolName)
	}

	for _, c := range mcpClients {
		nTools := len(serverTools[c.name])
		status := dimStyle.Render("  ✓")
		if c.cmd == nil {
			status = dimStyle.Render("  ○ (lazy — connects on first use)")
		}
		lines = append(lines,
			assistantLabelStyle.Render(fmt.Sprintf("  %s", c.name)),
			fmt.Sprintf("     %d tool(s)  %s", nTools, status),
		)
		if len(serverTools[c.name]) > 0 {
			// Show tools (compact comma-separated).
			const maxTools = 8
			toolNames := serverTools[c.name]
			if len(toolNames) > maxTools {
				lines = append(lines,
					dimStyle.Render("     tools: "+strings.Join(toolNames[:maxTools], ", ")+"..."))
			} else {
				lines = append(lines,
					dimStyle.Render("     tools: "+strings.Join(toolNames, ", ")))
			}
		}
		lines = append(lines, "")
	}

	// Cache info.
	lines = append(lines, dimStyle.Render("  Cache status: "+MCPCacheInfo()))
	lines = append(lines, "",
		dimStyle.Render("  Cache auto-refreshes every 24h (or when mcp.json changes)."),
		dimStyle.Render("  Tools load lazily on first use — no start-up delay."),
	)

	return lines
}
func helpLines() []string {
	return []string{
		dimStyle.Render("  ─── help ───"),
		"",
		assistantLabelStyle.Render("  Keyboard shortcuts"),
		dimStyle.Render("  Enter       send message"),
		dimStyle.Render("  /           open command menu"),
		dimStyle.Render("  ↑ ↓         navigate menu  (when idle: browse input history)"),
		dimStyle.Render("  Tab         autocomplete selected command"),
		dimStyle.Render("  Esc         close menu"),
		dimStyle.Render("  Ctrl+D      toggle dream mode"),
		dimStyle.Render("  Ctrl+L      deep expert re-run — re-sends last message with max-quality instructions"),
		dimStyle.Render("  Ctrl+O      toggle dim/gray line visibility"),
		dimStyle.Render("  PgUp/PgDn   scroll chat history"),
		dimStyle.Render("  /mouse      toggle mouse scroll (off by default — enables text selection)"),
		dimStyle.Render("  Ctrl+C      interrupt running response (press again to quit)"),
		"",
		assistantLabelStyle.Render("  Model / Thinking"),
		dimStyle.Render("  /model deepseek-v4-flash        fast & cheap ($0.14/M in)"),
		dimStyle.Render("  /model deepseek-v4-pro          more capable ($0.435/M in)"),
		dimStyle.Render("  /thinking                       toggle thinking on/off"),
		dimStyle.Render("  /thinking low|medium|high       set reasoning effort level"),
		dimStyle.Render("  /settings                       show all settings"),
		"",
		assistantLabelStyle.Render("  Slash commands"),
		dimStyle.Render("  /mcps                 list loaded MCP servers, tools, and cache status"),
		dimStyle.Render("  /agents               list all specialist agents"),
		dimStyle.Render("  /agent <name>         switch to a specialist agent"),
		dimStyle.Render("                         (default, go, frontend, react, seo, designer,"),
		dimStyle.Render("                          devops, security, python, leadresearch, trip, chess)"),
		dimStyle.Render("  /dream                start / stop dream mode (runs until Ctrl+D)"),
		dimStyle.Render("  /dream <N>            run exactly N dream cycles then stop"),
		dimStyle.Render("  /screenshot <url>     take a screenshot of a URL"),
		dimStyle.Render("  /readpage <url>       screenshot + OCR a web page"),
		dimStyle.Render("  /copy                 copy the last response to clipboard"),
		dimStyle.Render("  /export               save full conversation to conversation_<timestamp>.md"),
		dimStyle.Render("  /reflect              reflect on this session and save lessons to memory/"),
		dimStyle.Render("  /memory               show stored lessons and feedback stats"),
		dimStyle.Render("  /memory clear         wipe all stored lessons and feedback"),
		dimStyle.Render("  /clear                clear conversation history"),
		dimStyle.Render("  /lofi                 open a random lofi YouTube video in your browser"),
		dimStyle.Render("  /help                 show this help"),
		"",
		assistantLabelStyle.Render("  Skills"),
		dimStyle.Render("  /skills               list all available skills"),
		dimStyle.Render("  /skill <name> [args]  invoke a skill; args are passed via {{args}} or appended as context"),
		dimStyle.Render("  built-in skills:      code-review, fix, test, explain, docs,"),
		dimStyle.Render("                        optimize, security, refactor, git-summary, scaffold"),
		dimStyle.Render("  custom skills:        drop a .md file in skills/ directory"),
		"",
		assistantLabelStyle.Render("  Report saving"),
		dimStyle.Render("  SEO agents save reports as: ./seo_report_<project>.md"),
		dimStyle.Render("  Lead Research saves as:   ./lead_profile_<company>.md"),
		dimStyle.Render("  The AI will announce the exact path after each report."),
	}
}

// renderSlashMenu renders the filtered command popup above the input box.
func renderSlashMenu(items []*SlashCommand, selected, offset, width int) string {
	innerW := width - 2 // border takes 1 char each side

	var rows []string

	if len(items) == 0 {
		rows = append(rows, dimStyle.Render("  no matching commands"))
	} else {
		// Apply scroll window
		end := offset + slashMaxVisible
		if end > len(items) {
			end = len(items)
		}
		visible := items[offset:end]

		cmdW := 22
		descW := innerW - cmdW - 4
		if descW < 8 {
			descW = 8
		}

		for i, c := range visible {
			absIdx := offset + i // absolute index in full list

			cmd := c.Label
			if len([]rune(cmd)) > cmdW {
				cmd = string([]rune(cmd)[:cmdW-1]) + "…"
			}
			desc := c.Desc
			if len([]rune(desc)) > descW {
				desc = string([]rune(desc)[:descW-1]) + "…"
			}

			cmdPadded := fmt.Sprintf("%-*s", cmdW, cmd)

			if absIdx == selected {
				line := fmt.Sprintf("▶ %s  %s", cmdPadded, desc)
				rows = append(rows, slashSelStyle.Render(
					fmt.Sprintf("%-*s", innerW, line)))
			} else {
				rows = append(rows, slashCmdStyle.Render("  "+cmdPadded)+
					"  "+slashDescStyle.Render(desc))
			}
		}

		// Scroll indicator
		if len(items) > slashMaxVisible {
			above := offset
			below := len(items) - end
			indicator := ""
			if above > 0 && below > 0 {
				indicator = fmt.Sprintf("  ↑ %d above · ↓ %d below", above, below)
			} else if above > 0 {
				indicator = fmt.Sprintf("  ↑ %d more above", above)
			} else if below > 0 {
				indicator = fmt.Sprintf("  ↓ %d more below", below)
			}
			if indicator != "" {
				rows = append(rows, slashCatStyle.Render(indicator))
			}
		}
	}

	return slashBorderStyle.Width(innerW).Render(strings.Join(rows, "\n"))
}

func loadCachedCaps() (*ShellCaps, bool) {
	data, err := os.ReadFile(shellCapsFile)
	if err != nil {
		return nil, false
	}
	var caps ShellCaps
	if json.Unmarshal(data, &caps) != nil {
		return nil, false
	}
	return &caps, true
}

func settingsLines(s *AppSettings, caps *ShellCaps) []string {
	thinkingState := "off"
	if s.Thinking {
		thinkingState = fmt.Sprintf("on · effort: %s", s.ThinkingEffort)
	}
	lines := []string{
		dimStyle.Render("  ─── settings ───"),
		"",
		assistantLabelStyle.Render("  Model"),
		dimStyle.Render(fmt.Sprintf("  model    = %s", s.Model)),
		dimStyle.Render(fmt.Sprintf("  thinking = %s", thinkingState)),
		dimStyle.Render("  /model deepseek-v4-flash        — fast & cheap  ($0.14/M in · $0.28/M out)"),
		dimStyle.Render("  /model deepseek-v4-pro          — more capable  ($0.435/M in · $0.87/M out)"),
		dimStyle.Render("  /thinking                       — toggle thinking on/off"),
		dimStyle.Render("  /thinking low|medium|high       — set reasoning effort level"),
		"",
		assistantLabelStyle.Render("  OS / Shell"),
		dimStyle.Render(fmt.Sprintf("  os = %s  (edit settings.json or use /settings os windows|linux)", s.OS)),
		dimStyle.Render("  /settings probe   — re-scan PATH for available commands"),
		"",
	}
	if caps != nil {
		lines = append(lines, assistantLabelStyle.Render("  Available commands"))
		if len(caps.Available) > 0 {
			lines = append(lines, dimStyle.Render("  "+strings.Join(caps.Available, ", ")))
		} else {
			lines = append(lines, dimStyle.Render("  (none found)"))
		}
		lines = append(lines, "")
		lines = append(lines, assistantLabelStyle.Render("  Not available"))
		if len(caps.Unavailable) > 0 {
			lines = append(lines, dimStyle.Render("  "+strings.Join(caps.Unavailable, ", ")))
		}
		lines = append(lines, "",
			dimStyle.Render(fmt.Sprintf("  Last probed: %s ago · saved in shell_caps.json",
				time.Since(caps.ProbedAt).Round(time.Second))),
		)
	}
	return lines
}

func memoryLines() []string {
	lines := []string{
		dimStyle.Render("  ─── memory ───"),
		"",
		dimStyle.Render("  " + MemoryStats()),
		"",
	}
	lessons := LoadRecentLessons(20)
	if len(lessons) > 0 {
		lines = append(lines, assistantLabelStyle.Render("  Recent lessons"))
		for _, l := range lessons {
			lines = append(lines,
				dimStyle.Render(fmt.Sprintf("  [%-10s] %s", l.Type, l.Content)))
		}
		lines = append(lines, "")
	} else {
		lines = append(lines,
			dimStyle.Render("  No lessons yet — use /reflect after a productive session."),
			"",
		)
	}
	lines = append(lines,
		dimStyle.Render("  /reflect   — reflect on this session and save new lessons"),
		dimStyle.Render(fmt.Sprintf("  stored in   %s  and  %s", lessonsFile, feedbackFile)),
	)
	return lines
}

// ── conversation export ────────────────────────────────────────────────────────

var ansiEscRe = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

func stripANSI(s string) string {
	return ansiEscRe.ReplaceAllString(s, "")
}

func exportConversation(lines []string, filename string) error {
	var sb strings.Builder
	sb.WriteString("# Conversation Export\n\n")
	for _, line := range lines {
		sb.WriteString(stripANSI(line) + "\n")
	}
	return os.WriteFile(filename, []byte(sb.String()), 0o644)
}

// isDiffOutput detects whether a tool result contains a file diff box.
func isDiffOutput(s string) bool {
	return len(s) > 4 && (s[0] == 0xe2 && s[1] == 0x94 && s[2] == 0x8c)
}

func indentResult(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	const max = 6
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, "    "+l)
	}
	if len(out) > max {
		extra := len(out) - max
		out = out[:max]
		out = append(out, fmt.Sprintf("    … %d more lines", extra))
	}
	return strings.Join(out, "\n")
}

