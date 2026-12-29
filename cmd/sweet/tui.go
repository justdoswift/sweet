package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/justdoswift/sweet/sweet"
)

// The terminal front end follows Amp's shape: the conversation above, and a
// bordered input box pinned to the bottom. The box's top edge carries the
// token count and the model, its bottom edge the run state and the checkout;
// the transcript keeps tool calls to one line each and typesets answers as
// markdown.

type itemKind int

const (
	itemUser itemKind = iota
	itemAssistant
	itemThinking
	itemToolGroup
	itemNote
)

// toolCall is one tool execution inside a group of consecutive calls.
type toolCall struct {
	name    string
	args    string
	toolID  string
	parent  string
	running bool
	err     bool
	setup   bool
	started time.Time
	ended   time.Time
	// durationMs is Pi's own tool_execution_end duration when reported.
	durationMs int64

	// subagentMode and subagents describe a subagent call: pi-subagents
	// streams live child state through tool_execution_update, which lands here.
	subagentMode string
	subagents    []subagentChild
	// children are nested tool names invoked through this call (a codemode
	// script's bash, a workflow's subagent_launch), used for the status line.
	children []string
	// ops are the real operations inside this call (a codemode call has its
	// nested tools; other tools have one op) for the Amp-style summary.
	// opsLive switches from the parsed codemode script to exact nested events.
	ops     []toolOp
	opsLive bool
}

type item struct {
	kind itemKind
	text string // user prompt, assistant markdown, or note

	// thinkingTokens is the completed thinking block's token count. While the
	// block is still streaming this is zero and the row reads "thinking…".
	thinkingTokens int

	// conclusion marks the assistant's final answer to a turn, so a divider
	// can separate it from the progress updates and tool calls above it.
	conclusion bool

	tools []toolCall // itemToolGroup

	lines      []sweet.Line // assistant markdown, cached for width
	cacheW     int
	cacheFor   string
	cacheBytes int                 // approximate retained size of lines, for the cache budget
	mdCache    sweet.MarkdownCache // streaming assistant block cache

	// textBuf accumulates streamed text without quadratic string concat.
	textBuf *strings.Builder

	// spilled text lives in the transcript spill file instead of memory.
	spilled  bool
	spillOff int64
	spillLen int

	// height cache lets off-screen items be sized without keeping rendered lines.
	hDone     bool
	hLines    int
	hW        int
	hKey      string
	keepFrame uint64
}

type frameEntry struct {
	idx          int
	start        int // first line, including gaps and conclusion divider
	displayStart int // first line of the item's rendered output
	h            int
	hasGap       bool
	hasDivider   bool
	isTool       bool
}

type keyKind int

const (
	keyRune keyKind = iota
	keyEnter
	keyNewline
	keyBackspace
	keyDelete
	keyLeft
	keyRight
	keyUp
	keyDown
	keyHome
	keyEnd
	keyPgUp
	keyPgDn
	keyCtrlC
	keyCtrlD
	keyCtrlA
	keyCtrlU
	keyCtrlL
	keyCtrlO
	keyCtrlP
	keyCtrlT
	keyCtrlV
	keyPaste
	keyEsc
	keyTab
	keyMouse
)

type keyEvent struct {
	kind  keyKind
	r     rune
	shift bool   // Shift held for arrow/Home/End selection
	text  string // bracketed paste payload

	// mouse events: 1-based cell and SGR button number
	x, y    int
	button  int
	release bool
}

// cellPos is a 1-based terminal cell, as mouse reports use.
type cellPos struct{ x, y int }

type cmdResult struct {
	kind    string
	resp    sweet.Record
	err     error
	payload string
	text    string
	shown   string
	images  []sweet.Image
}

// modelInfo is one model Pi can switch to.
type modelInfo struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Provider      string `json:"provider"`
	ContextWindow int    `json:"contextWindow"`
	Reasoning     bool   `json:"reasoning"`
}

// effortHit is one effort level's cells on the picker's effort row.
type effortHit struct {
	X1, X2, Idx int
}

// modelPicker is the model chooser drawn above the input box.
type modelPicker struct {
	open    bool
	models  []modelInfo
	filter  string
	cursor  int
	scroll  int
	levels  []string
	levelIx int

	// hit regions, relative to the panel's first line
	hitModels   map[int]int
	hitEffort   int
	hitEffortAt []effortHit
}

// sessionStats is the running time and speed accounting for the TUI session,
// modelled on dsh's session statistics dialog.
type sessionStats struct {
	turns        int
	totalTime    time.Duration // wall time from prompt to settle across completed turns
	steps        int
	llmTime      time.Duration
	toolTime     time.Duration
	setupTime    time.Duration
	setupCalls   int
	ttftTime     time.Duration
	ttftSteps    int
	decodeTime   time.Duration
	decodeTokens int
	speedSamples []float64 // measured per-reply output speeds for the median
}

// nestedToolStart tracks a tool call made inside codemode or a subagent so the
// status line can name the real work and setup installs can be timed.
type nestedToolStart struct {
	name    string
	started time.Time
	setup   bool
}

// tuiPhase is the current stage of a turn, so the footer can say what is
// actually happening instead of calling every non-tool moment "thinking".
type tuiPhase uint8

const (
	phaseNone tuiPhase = iota
	phaseSending
	phaseWaiting
	phaseThinking
	phaseAnswering
	phaseCallingTool
	phaseNextStep
	phaseRetrying
)

type tui struct {
	client *sweet.Client

	width, height int
	items         []item
	streamIdx     int // index of the assistant item being streamed, -1 if none
	thinkIdx      int // index of the thinking item being streamed, -1 if none

	input   []rune
	cursor  int
	history []string
	histIdx int
	images  []sweet.Image // images copied into the input box

	busy            bool
	statusOverride  string
	agentSwitching  string
	agentSwitchDone chan agentSwitchResult
	streaming       bool
	thinkStarted    time.Time // when the current response (user prompt) began; runs through tools until settled
	now             func() time.Time
	phase           tuiPhase
	callingTool     string
	retryAttempt    int
	retryError      string
	retryNoted      int
	pendingError    string
	aborting        bool
	abortNoted      bool
	parseErrorSeen  bool
	exitMessage     string

	compacting          bool
	compactionStarted   time.Time
	compactionErr       string
	compactionAborted   bool
	compactionEventSeen bool // a compaction_start/end event arrived for the current request
	queued              []queuedPrompt

	statsOpen        bool
	stats            sessionStats
	turnBase         sessionStats
	sessionID        string
	sessionFile      string
	lastAnswer       string
	requestStarted   time.Time    // when the current LLM request began
	firstTokenAt     time.Time    // when its first delta arrived
	firstReasoningAt time.Time    // when its first reasoning output arrived
	firstTextAt      time.Time    // when its first answer text arrived
	streamMarks      []streamMark // content arrival timeline of the reply being streamed
	streamBytes      int          // cumulative streamed content bytes
	toolStarts       map[string]time.Time
	nestedStarts     map[string]nestedToolStart

	model          string
	modelID        string
	modelProvider  string
	thinking       string
	trace          *sessionTrace
	tokens         int
	contextTokens  int    // latest valid assistant usage, for the context badge
	contextWindow  int    // current model's context window
	contextKnown   bool   // false until usage is valid (e.g. after compaction)
	thinkingTokens int    // current assistant step's thinking token count
	thinkText      string // streamed thinking text, only used to estimate tokens
	thinkBuf       *strings.Builder
	thinkCJK       int // incremental estimator: CJK runes seen in thinkText
	thinkOther     int // incremental estimator: other runes seen in thinkText
	spillFile      *os.File
	spillNext      int64
	frameLayout    []frameEntry
	frameSeq       uint64
	cwd            string
	branch         string
	scroll         int
	scrollTotal    int // transcript lines at the last frame, for anchoring a scrolled viewport
	scrollMax      int // maximum scroll at the last frame
	historyLoader  *sessionHistoryLoader

	showTools          bool // show tool-call summary rows; off by default (persisted via /tools)
	autoCompactPercent int  // 0 disables; otherwise auto-compact when context usage is above this percent
	expandTools        bool
	theme              themeColors // semantic colors inherited from a Gexi pane, if any
	themeFile          string      // live theme snapshot written by Gexi, when launched there

	// Drag selection over the painted screen; dragging copies on release.
	selecting bool
	selActive bool
	selMoved  bool
	selStart  cellPos
	selEnd    cellPos
	screen    []sweet.Line // rows from the last frame, kept for copying

	// Composer input selection. Anchor is fixed while cursor moves; the
	// normalized range [min,max) is highlighted and deleted as one block.
	inputSelecting bool
	inputSelAnchor int
	inputDragging  bool
	inputHitTop    int
	inputHitBottom int
	inputHitLeft   int
	inputHitWidth  int
	inputWinStart  int

	// Incremental output state: the raw themed rows last sent to the terminal.
	renderReady     bool
	renderRows      []string
	renderW         int
	renderH         int
	renderCursorRow int
	renderCursorCol int

	toolRows map[int]bool // screen rows that hold a tool group's summary
	modelHit struct{ row, x1, x2 int }
	picker   modelPicker

	// Active runtime label (bottom-left badge) and the /agent-switch picker.
	agentName   string
	agentPicker agentPicker

	// Version/agent info popup opened by clicking the ⓘ icon in the
	// composer's bottom-left corner.
	infoOpen bool
	infoHit  struct{ row, x1, x2 int }

	// /tree and /fork picker, and the result of navigating the session
	// tree through the hidden Pi extension command.
	sessionPicker sessionPicker
	treeNavReady  bool
	treeNavText   string

	// Task checklist maintained by the model's checklist tool: the composer
	// progress badge, its popup, and their mouse hit boxes.
	checklist        []checklistItem
	checklistOpen    bool
	checklistScroll  int
	checklistVisible int
	checklistHit     struct{ row, x1, x2 int }
	checklistTop     int
	checklistBottom  int

	// Subagent list/detail panel opened from the composer's subagent status.
	subagentOpen          bool
	subagentDetail        bool
	subagentSelected      int
	subagentScroll        int
	subagentVisible       int
	subagentDetailScroll  int
	subagentDetailTotal   int
	subagentDetailVisible int
	subagentHitRel        map[int]int
	subagentHits          map[int]int
	subagentTop           int
	subagentBottom        int
	subagentStatusHit     struct{ row, x1, x2 int }

	pickerModelRows  map[int]int
	pickerEffortRow  int
	pickerEffortHits []effortHit
	pickerTop        int
	pickerBottom     int

	// Slash command palette shown above the composer when the input begins
	// with "/". Dynamic commands come from Pi; builtins run in Sweet.
	slashCmds      []slashCommand
	slashIndex     int
	slashScroll    int
	slashDismissed bool
	slashHitRel    map[int]int
	slashHits      map[int]int
	slashTop       int
	slashBottom    int

	responses chan cmdResult
	quit      bool
}

func runTUI(client *sweet.Client) int {
	fd := int(os.Stdin.Fd())
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return runPlainREPL(client)
	}
	defer term.Restore(fd, oldState)

	t := &tui{client: client, model: "pi", agentName: sweetAgentName(), streamIdx: -1, thinkIdx: -1, toolStarts: map[string]time.Time{}, responses: make(chan cmdResult, 8)}
	defer t.resetTranscriptMemory()
	t.theme = loadThemeColors()
	t.themeFile = strings.TrimSpace(os.Getenv("GEXI_THEME_FILE"))
	prefs := loadSettings()
	t.showTools = prefs.ShowTools
	t.autoCompactPercent = prefs.AutoCompactPercent
	t.cwd, t.branch = cwdAndBranch()
	t.loadState()
	reportGexiEvent("session.start", "", t.sessionID)
	t.trace = newSessionTrace("tui")
	defer t.trace.close()
	t.trace.note("session", map[string]any{
		"session_id":   t.sessionID,
		"session_file": t.sessionFile,
		"cwd":          t.cwd,
		"branch":       t.branch,
		"model":        t.modelID,
		"provider":     t.modelProvider,
		"thinking":     t.thinking,
	})

	keys := make(chan keyEvent, 64)
	go readKeys(os.Stdin, keys)
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)

	// SGR mouse reporting: clicks toggle the pinned tool group and the wheel
	// scrolls the transcript.
	fmt.Print("\x1b[?1049h\x1b[?25l\x1b[2J\x1b[?1002h\x1b[?1006h\x1b[?2004h\x1b[>1u")
	defer func() {
		fmt.Print("\x1b[<u\x1b[0m\x1b[?2004l\x1b[?1006l\x1b[?1002l\x1b[?25h\x1b[?1049l")
		if t.exitMessage != "" {
			fmt.Fprintln(os.Stderr, t.exitMessage)
		}
	}()
	t.size()
	t.draw()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	shimmer := time.NewTicker(shimmerFrameInterval)
	defer shimmer.Stop()
	pace := newFramePace(frameInterval)
	defer pace.stop()

	for !t.quit {
		// Interactive and lifecycle events paint immediately; streamed deltas
		// only mark the frame as due so they coalesce into one paint per frame.
		immediate := true
		frameDue := false
		select {
		case k, ok := <-keys:
			if !ok {
				t.quit = true
				break
			}
			t.onKey(k)
		case ev := <-t.client.Events():
			t.onEvent(ev)
			if ev.Type == "message_update" || ev.Type == "tool_execution_update" {
				immediate = false
			}
		case r := <-t.responses:
			t.onResponse(r)
		case res := <-t.agentSwitchDone:
			t.finishAgentSwitch(res)
		case <-winch:
			t.size()
		case <-interrupt:
			if t.agentSwitching != "" {
				continue
			}
			if t.busy || t.compacting {
				t.abort()
			} else {
				t.quit = true
			}
		case <-shimmer.C:
			if !t.shimmerActive() {
				continue
			}
		case <-pace.due():
			frameDue = pace.ready(time.Now())
		case <-ticker.C:
			themeChanged := t.refreshTheme()
			settingsChanged := t.refreshSettingsFile()
			if t.busy {
				t.trace.maybeWriteSummary(15 * time.Second)
			} else if !t.compacting && !themeChanged && !settingsChanged {
				continue
			}
		case <-t.client.Done():
			if !t.quit {
				reason := errorSummary(t.client.StderrText(), "模型运行时已退出")
				t.exitMessage = "连接已断开：" + reason
			}
			t.quit = true
		}
		if !t.quit {
			if frameDue || pace.shouldDraw(time.Now(), immediate) {
				t.draw()
			}
		}
	}
	reportGexiEvent("session.end", "", t.sessionID)
	return 0
}

func cwdAndBranch() (string, string) {
	dir, err := os.Getwd()
	if err != nil {
		return "", ""
	}
	shown := dir
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if dir == home {
			shown = "~"
		} else if strings.HasPrefix(dir, home+"/") {
			shown = "~" + strings.TrimPrefix(dir, home)
		}
	}
	branch := ""
	if out, err := exec.Command("git", "-C", dir, "symbolic-ref", "--short", "HEAD").Output(); err == nil {
		branch = strings.TrimSpace(string(out))
	} else if out, err := exec.Command("git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
		branch = strings.TrimSpace(string(out))
		if branch == "HEAD" {
			branch = ""
		}
	}
	return shown, branch
}

// loadState asks Pi which model the session uses and how many tokens its
// last answer took, so a restored conversation opens with its box filled in.
func (t *tui) loadState() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if resp, err := t.client.Call(ctx, map[string]any{"type": "get_state"}); err == nil && resp.Success {
		var state struct {
			Model *struct {
				ID            string `json:"id"`
				Name          string `json:"name"`
				Provider      string `json:"provider"`
				ContextWindow int    `json:"contextWindow"`
			} `json:"model"`
			ThinkingLevel string `json:"thinkingLevel"`
			SessionFile   string `json:"sessionFile"`
			SessionID     string `json:"sessionId"`
		}
		if json.Unmarshal(resp.Data, &state) == nil {
			if state.Model != nil {
				t.modelID, t.modelProvider = state.Model.ID, state.Model.Provider
				if state.Model.ContextWindow > 0 {
					t.contextWindow = state.Model.ContextWindow
				}
				if state.Model.Name != "" {
					t.model = state.Model.Name
				} else if state.Model.ID != "" {
					t.model = state.Model.ID
				}
			}
			t.thinking = state.ThinkingLevel
			t.sessionID, t.sessionFile = state.SessionID, state.SessionFile
		}
	}
	// Pi's get_messages only returns the post-compaction context. Read the
	// session file for the whole active branch so a reopened session can be
	// scrolled back through the turns compaction folded away.
	leafID := ""
	if resp, err := t.client.CallLeafID(ctx); err == nil && resp.Success {
		var tree struct {
			LeafID *string `json:"leafId"`
		}
		if json.Unmarshal(resp.Data, &tree) == nil && tree.LeafID != nil {
			leafID = *tree.LeafID
		}
	}
	if t.sessionFile != "" && t.loadSessionFileHistory(t.sessionFile, leafID) {
		t.loadSlashCommands()
		return
	}
	if resp, err := t.client.Call(ctx, map[string]any{"type": "get_messages"}); err == nil && resp.Success {
		var data struct {
			Messages []json.RawMessage `json:"messages"`
		}
		if json.Unmarshal(resp.Data, &data) == nil {
			t.restoreHistory(data.Messages)
		}
	}
	t.loadSlashCommands()
}

func (t *tui) size() {
	if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 && h > 0 {
		t.width, t.height = w, h
	}
}

// readKeys decodes raw terminal bytes into keys. Escape sequences for the
// cursor and paging keys are read to their final byte; a lone ESC is ignored.
func readKeys(f *os.File, out chan<- keyEvent) {
	defer close(out)
	raw := make(chan []byte, 16)
	go func() {
		defer close(raw)
		tmp := make([]byte, 256)
		for {
			n, err := f.Read(tmp)
			if n > 0 {
				raw <- append([]byte(nil), tmp[:n]...)
			}
			if err != nil {
				return
			}
		}
	}()
	var buf []byte
	wait := func() bool {
		more, ok := <-raw
		if !ok {
			return false
		}
		buf = append(buf, more...)
		return true
	}
	// waitShort gives a lone ESC (or an unfinished escape sequence) a moment
	// to be completed by the rest of the sequence, without blocking the key
	// for good.
	waitShort := func(d time.Duration) bool {
		select {
		case more, ok := <-raw:
			if !ok {
				return false
			}
			buf = append(buf, more...)
			return true
		case <-time.After(d):
			return false
		}
	}
	for {
		for len(buf) > 0 {
			b := buf[0]
			if b == 0x1b {
				// Bracketed paste: text arrives as one key so newlines stay in
				// the input box. An empty paste is how terminals signal an image
				// on the clipboard; Sweet then reads the clipboard itself.
				const pasteStart, pasteEnd = "\x1b[200~", "\x1b[201~"
				if len(buf) >= 2 && buf[1] == '[' && strings.HasPrefix(pasteStart, string(buf)) {
					if waitShort(60 * time.Millisecond) {
						continue
					}
				}
				if strings.HasPrefix(string(buf), pasteStart) {
					rest := buf[len(pasteStart):]
					i := strings.Index(string(rest), pasteEnd)
					if i < 0 {
						if wait() {
							continue
						}
						buf = nil
						break
					}
					out <- keyEvent{kind: keyPaste, text: string(rest[:i])}
					buf = rest[i+len(pasteEnd):]
					continue
				}
				if len(buf) >= 2 && (buf[1] == '\r' || buf[1] == '\n') {
					// Alt/Option+Enter: ESC followed by Enter inserts a newline.
					buf = buf[2:]
					out <- keyEvent{kind: keyNewline}
					continue
				}
				if len(buf) == 1 {
					if waitShort(40 * time.Millisecond) {
						continue
					}
					buf = buf[1:]
					out <- keyEvent{kind: keyEsc}
					continue
				}
				if buf[1] != '[' && buf[1] != 'O' {
					buf = buf[1:]
					out <- keyEvent{kind: keyEsc}
					continue
				}
				end := -1
				for i := 2; i < len(buf); i++ {
					if buf[i] >= 0x40 && buf[i] <= 0x7e {
						end = i
						break
					}
				}
				if end < 0 {
					if waitShort(60 * time.Millisecond) {
						continue
					}
					buf = buf[1:]
					out <- keyEvent{kind: keyEsc}
					continue
				}
				seq := string(buf[2 : end+1])
				buf = buf[end+1:]
				if strings.HasPrefix(seq, "<") {
					if ev, ok := mouseEvent(seq); ok {
						out <- ev
					}
					continue
				}
				if k, ok := escapeKey(seq); ok {
					out <- keyEvent{kind: k, shift: escapeShift(seq)}
				}
				continue
			}
			if b == 0x7f {
				buf = buf[1:]
				out <- keyEvent{kind: keyBackspace}
				continue
			}
			if b < 0x20 {
				buf = buf[1:]
				switch b {
				case '\r':
					if len(buf) > 0 && buf[0] == '\n' {
						buf = buf[1:]
						out <- keyEvent{kind: keyNewline}
					} else {
						out <- keyEvent{kind: keyEnter}
					}
				case '\n':
					// LF (including Ctrl+J and pasted multi-line text) inserts a
					// newline; Enter normally arrives as CR.
					out <- keyEvent{kind: keyNewline}
				case 0x09:
					out <- keyEvent{kind: keyTab}
				case 0x08:
					out <- keyEvent{kind: keyBackspace}
				case 0x03:
					out <- keyEvent{kind: keyCtrlC}
				case 0x04:
					out <- keyEvent{kind: keyCtrlD}
				case 0x01:
					out <- keyEvent{kind: keyCtrlA}
				case 0x15:
					out <- keyEvent{kind: keyCtrlU}
				case 0x0c:
					out <- keyEvent{kind: keyCtrlL}
				case 0x0f:
					out <- keyEvent{kind: keyCtrlO}
				case 0x10:
					out <- keyEvent{kind: keyCtrlP}
				case 0x14:
					out <- keyEvent{kind: keyCtrlT}
				case 0x16:
					out <- keyEvent{kind: keyCtrlV}
				}
				continue
			}
			if b < 0x80 {
				buf = buf[1:]
				out <- keyEvent{kind: keyRune, r: rune(b)}
				continue
			}
			if !utf8.FullRune(buf) {
				break
			}
			ru, size := utf8.DecodeRune(buf)
			buf = buf[size:]
			if ru != utf8.RuneError {
				out <- keyEvent{kind: keyRune, r: ru}
			}
		}
		if !wait() {
			return
		}
	}
}

// mouseEvent reads an SGR mouse report: ESC [ < button ; x ; y M (press) or
// m (release).
func mouseEvent(seq string) (keyEvent, bool) {
	if len(seq) < 2 || (seq[len(seq)-1] != 'M' && seq[len(seq)-1] != 'm') {
		return keyEvent{}, false
	}
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(seq[:len(seq)-1], "<"), ";"), ";")
	if len(parts) != 3 {
		return keyEvent{}, false
	}
	button, err1 := strconv.Atoi(parts[0])
	x, err2 := strconv.Atoi(parts[1])
	y, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return keyEvent{}, false
	}
	return keyEvent{kind: keyMouse, button: button, x: x, y: y, release: seq[len(seq)-1] == 'm'}, true
}

func enhancedControlKey(code, modifier int) (keyKind, bool) {
	if modifier < 1 {
		modifier = 1
	}
	bits := modifier - 1
	ctrl := bits&4 != 0
	if code == 27 {
		// Kitty/CSI-u sends a plain Esc as CSI 27u (or 27;1u).
		return keyEsc, true
	}
	if code == 13 {
		if modifier == 1 {
			return keyEnter, true
		}
		return keyNewline, true
	}
	if code == 9 {
		return keyTab, true
	}
	if !ctrl {
		return 0, false
	}
	switch code {
	case 'c', 'C':
		return keyCtrlC, true
	case 'd', 'D':
		return keyCtrlD, true
	case 'a', 'A':
		return keyCtrlA, true
	case 'u', 'U':
		return keyCtrlU, true
	case 'l', 'L':
		return keyCtrlL, true
	case 'o', 'O':
		return keyCtrlO, true
	case 'p', 'P':
		return keyCtrlP, true
	case 't', 'T':
		return keyCtrlT, true
	case 'v', 'V':
		return keyCtrlV, true
	case 'j', 'J':
		return keyNewline, true
	}
	return 0, false
}

// escapeShift reports whether a CSI key sequence carries the Shift bit
// (xterm modifier = 1 + bitmask). It is used for arrow/Home/End ranges.
func escapeShift(seq string) bool {
	body := seq
	if strings.HasSuffix(body, "~") || strings.HasSuffix(body, "u") {
		body = body[:len(body)-1]
	} else if body != "" {
		body = body[:len(body)-1]
	}
	parts := strings.Split(body, ";")
	if len(parts) < 2 {
		return false
	}
	field := strings.SplitN(parts[len(parts)-1], ":", 2)[0]
	m, err := strconv.Atoi(field)
	return err == nil && m >= 1 && (m-1)&1 != 0
}

func escapeKey(seq string) (keyKind, bool) {
	if seq == "" {
		return 0, false
	}
	if strings.HasSuffix(seq, "u") {
		// Kitty/CSI-u encodes modified keys as CSI codepoint[;modifier]u.
		// With the enhanced keyboard protocol enabled for multiline input,
		// Ctrl+C arrives as 99;5u instead of raw 0x03.
		parts := strings.Split(strings.TrimSuffix(seq, "u"), ";")
		code, err := strconv.Atoi(parts[0])
		if err == nil {
			modifier := 1
			if len(parts) >= 2 {
				mod := strings.SplitN(parts[1], ":", 2)[0]
				if m, e := strconv.Atoi(mod); e == nil {
					modifier = m
				}
			}
			if k, ok := enhancedControlKey(code, modifier); ok {
				return k, true
			}
		}
		return 0, false
	}
	if seq[len(seq)-1] != '~' {
		switch seq[len(seq)-1] {
		case 'A':
			return keyUp, true
		case 'B':
			return keyDown, true
		case 'C':
			return keyRight, true
		case 'D':
			return keyLeft, true
		case 'H':
			return keyHome, true
		case 'F':
			return keyEnd, true
		}
		return 0, false
	}
	num := strings.SplitN(strings.TrimSuffix(seq, "~"), ";", 2)[0]
	switch num {
	case "1", "7":
		return keyHome, true
	case "4", "8":
		return keyEnd, true
	case "3":
		return keyDelete, true
	case "5":
		return keyPgUp, true
	case "6":
		return keyPgDn, true
	case "13":
		return keyNewline, true
	case "27":
		// xterm modifyOtherKeys: CSI 27;<modifier>;<codepoint>~
		parts := strings.Split(strings.TrimSuffix(seq, "~"), ";")
		if len(parts) >= 3 {
			code, err1 := strconv.Atoi(parts[2])
			mod, err2 := strconv.Atoi(parts[1])
			if err1 == nil && err2 == nil {
				if k, ok := enhancedControlKey(code, mod); ok {
					return k, true
				}
			}
		}
	}
	return 0, false
}

func (t *tui) onKey(k keyEvent) {
	if t.agentSwitching != "" {
		return
	}
	if k.kind != keyMouse {
		t.clearSelection()
		t.clearCopiedNotice()
	}
	if t.infoOpen && k.kind != keyMouse {
		if k.kind == keyEsc || k.kind == keyCtrlC || k.kind == keyEnter {
			t.infoOpen = false
		}
		return
	}
	if t.agentPicker.open && k.kind != keyMouse {
		t.onAgentPickerKey(k)
		return
	}
	if t.sessionPicker.open && k.kind != keyMouse {
		t.onSessionPickerKey(k)
		return
	}
	if t.subagentOpen && k.kind != keyMouse {
		t.onSubagentKey(k)
		return
	}
	if t.picker.open && k.kind != keyMouse {
		t.onPickerKey(k)
		return
	}
	if t.checklistOpen && k.kind != keyMouse {
		t.onChecklistKey(k)
		return
	}
	if t.statsOpen && k.kind != keyMouse {
		if k.kind == keyCtrlT || k.kind == keyEsc {
			t.statsOpen = false
		}
		return
	}
	if k.kind != keyMouse {
		if matches := t.slashMatches(); len(matches) > 0 {
			switch k.kind {
			case keyUp:
				if t.slashIndex > 0 {
					t.slashIndex--
				} else {
					t.slashIndex = len(matches) - 1
				}
				return
			case keyDown:
				if t.slashIndex < len(matches)-1 {
					t.slashIndex++
				} else {
					t.slashIndex = 0
				}
				return
			case keyTab:
				t.completeSlash(matches)
				return
			case keyEnter:
				t.executeSlashCommand(matches[t.slashSelected(len(matches))], "")
				return
			case keyEsc:
				t.slashDismissed = true
				return
			}
		}
	}
	switch k.kind {
	case keyRune:
		t.deleteInputSelection()
		t.input = append(t.input, 0)
		copy(t.input[t.cursor+1:], t.input[t.cursor:])
		t.input[t.cursor] = k.r
		t.cursor++
		t.slashInputChanged()
	case keyEnter:
		t.submit()
	case keyNewline:
		t.insertText("\n")
	case keyBackspace:
		if t.deleteInputSelection() {
			t.slashInputChanged()
		} else if t.cursor > 0 {
			t.input = append(t.input[:t.cursor-1], t.input[t.cursor:]...)
			t.cursor--
		} else if len(t.images) > 0 {
			t.images = t.images[:len(t.images)-1]
		}
		t.slashInputChanged()
	case keyDelete:
		if !t.deleteInputSelection() && t.cursor < len(t.input) {
			t.input = append(t.input[:t.cursor], t.input[t.cursor+1:]...)
		}
		t.slashInputChanged()
	case keyLeft:
		t.moveInputCursor(-1, k.shift)
	case keyRight:
		t.moveInputCursor(1, k.shift)
	case keyHome:
		t.jumpInputCursor(0, k.shift)
	case keyEnd:
		t.jumpInputCursor(len(t.input), k.shift)
	case keyUp:
		t.clearInputSelection()
		if len(t.history) > 0 {
			if t.histIdx > 0 {
				t.histIdx--
			}
			t.input = []rune(t.history[t.histIdx])
			t.cursor = len(t.input)
		}
	case keyDown:
		t.clearInputSelection()
		if t.histIdx < len(t.history)-1 {
			t.histIdx++
			t.input = []rune(t.history[t.histIdx])
			t.cursor = len(t.input)
		} else {
			t.histIdx = len(t.history)
			t.input, t.cursor = nil, 0
		}
	case keyPgUp:
		t.scroll += t.page()
	case keyPgDn:
		if t.scroll -= t.page(); t.scroll < 0 {
			t.scroll = 0
		}
	case keyEsc:
		if t.inputSelecting {
			t.clearInputSelection()
		} else {
			t.withdrawQueuedPrompt()
		}
	case keyCtrlC:
		if t.busy || t.compacting {
			t.abort()
		} else {
			t.quit = true
		}
	case keyCtrlD:
		if t.deleteInputSelection() {
			t.slashInputChanged()
		} else if len(t.input) == 0 {
			t.quit = true
		} else if t.cursor < len(t.input) {
			t.input = append(t.input[:t.cursor], t.input[t.cursor+1:]...)
		}
	case keyCtrlA:
		if len(t.input) > 0 {
			t.inputSelecting = true
			t.inputSelAnchor = 0
			t.cursor = len(t.input)
		}
	case keyCtrlU:
		if !t.deleteInputSelection() {
			t.input = append([]rune(nil), t.input[t.cursor:]...)
			t.cursor = 0
		}
		t.clearInputSelection()
		t.images = nil
		t.slashInputChanged()
	case keyCtrlL:
		// The next draw repaints everything anyway.
	case keyCtrlO:
		t.expandTools = !t.expandTools
	case keyCtrlP:
		t.openPicker()
	case keyCtrlT:
		t.statsOpen = !t.statsOpen
	case keyCtrlV:
		t.pasteClipboard()
	case keyPaste:
		if k.text != "" {
			t.insertText(k.text)
		} else {
			t.attachClipboardImage()
		}
	case keyMouse:
		t.onMouse(k)
	}
}

// normalizeInputText turns pasted line endings into newlines and expands tabs
// to spaces. Control characters have no reliable cell width in a terminal and
// would otherwise draw past the composer border.
func normalizeInputText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteRune(r)
		case r == '\t':
			b.WriteString("    ")
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			// Drop terminal control bytes pasted from tool output.
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// insertText inserts pasted text at the cursor. Newlines stay in the input
// rather than submitting the prompt.
func (t *tui) insertText(s string) {
	s = normalizeInputText(s)
	rs := []rune(s)
	if len(rs) == 0 {
		return
	}
	t.deleteInputSelection()
	t.input = append(t.input, make([]rune, len(rs))...)
	copy(t.input[t.cursor+len(rs):], t.input[t.cursor:])
	copy(t.input[t.cursor:], rs)
	t.cursor += len(rs)
	t.slashInputChanged()
}

func (t *tui) inputSelection() (start, end int, ok bool) {
	if !t.inputSelecting {
		return 0, 0, false
	}
	a, b := t.inputSelAnchor, t.cursor
	if a > b {
		a, b = b, a
	}
	if a < 0 {
		a = 0
	}
	if b > len(t.input) {
		b = len(t.input)
	}
	if a >= b {
		return 0, 0, false
	}
	return a, b, true
}

func (t *tui) clearInputSelection() {
	t.inputSelecting = false
	t.inputSelAnchor = 0
}

func (t *tui) deleteInputSelection() bool {
	s, e, ok := t.inputSelection()
	if !ok {
		return false
	}
	t.input = append(t.input[:s], t.input[e:]...)
	t.cursor = s
	t.clearInputSelection()
	return true
}

func (t *tui) moveInputCursor(delta int, extend bool) {
	if !extend {
		if s, e, ok := t.inputSelection(); ok {
			if delta < 0 {
				t.cursor = s
			} else {
				t.cursor = e
			}
			t.clearInputSelection()
			return
		}
	}
	next := t.cursor + delta
	if next < 0 {
		next = 0
	}
	if next > len(t.input) {
		next = len(t.input)
	}
	t.jumpInputCursor(next, extend)
}

func (t *tui) jumpInputCursor(pos int, extend bool) {
	if pos < 0 {
		pos = 0
	}
	if pos > len(t.input) {
		pos = len(t.input)
	}
	if !extend {
		t.cursor = pos
		t.clearInputSelection()
		return
	}
	if !t.inputSelecting {
		t.inputSelAnchor = t.cursor
	}
	t.cursor = pos
	t.inputSelecting = t.cursor != t.inputSelAnchor
}

// inputLineRanges mirrors wrapInput's wrapping and records each displayed
// line's absolute rune range, so mouse drags can map cells to input offsets.
func inputLineRanges(rs []rune, innerW int) [][2]int {
	if len(rs) == 0 {
		return [][2]int{{0, 0}}
	}
	if innerW < 1 {
		innerW = 1
	}
	var out [][2]int
	start, curW, lineLen := 0, 0, 0
	for i, r := range rs {
		if r == '\n' {
			out = append(out, [2]int{start, i})
			start, curW, lineLen = i+1, 0, 0
			continue
		}
		rw := sweet.RuneWidth(r)
		if rw < 0 {
			rw = 0
		}
		if curW+rw > innerW && lineLen > 0 {
			out = append(out, [2]int{start, i})
			start, curW, lineLen = i, 0, 0
		}
		curW += rw
		lineLen++
	}
	return append(out, [2]int{start, len(rs)})
}

func (t *tui) inputIndexAt(x, y int) (int, bool) {
	if y < t.inputHitTop || y > t.inputHitBottom || t.inputHitWidth < 1 {
		return 0, false
	}
	ranges := inputLineRanges(t.input, t.inputHitWidth)
	row := t.inputWinStart + y - t.inputHitTop
	if row < 0 || row >= len(ranges) {
		return 0, false
	}
	start, end := ranges[row][0], ranges[row][1]
	col := x - t.inputHitLeft
	if col < 0 {
		col = 0
	}
	idx, used := start, 0
	for idx < end {
		rw := sweet.RuneWidth(t.input[idx])
		if rw < 0 {
			rw = 0
		}
		if col < used+rw {
			if col-used > rw/2 {
				idx++
			}
			return idx, true
		}
		used += rw
		idx++
	}
	return end, true
}

func inputLineSpans(line []rune, lineStart, selStart, selEnd int, hasSel bool) sweet.Line {
	var out sweet.Line
	var b strings.Builder
	style := ""
	started := false
	flush := func() {
		if b.Len() > 0 {
			out = append(out, sweet.Span{Text: b.String(), Style: style})
			b.Reset()
		}
	}
	for i, r := range line {
		st := ""
		if hasSel && lineStart+i >= selStart && lineStart+i < selEnd {
			st = "7"
		}
		if started && st != style {
			flush()
		}
		style, started = st, true
		b.WriteRune(r)
	}
	flush()
	if len(out) == 0 {
		return sweet.Line{{Text: ""}}
	}
	return out
}

// attachImage stores one pasted image as base64 for Pi's prompt command.
func (t *tui) attachImage(data []byte) {
	t.images = append(t.images, sweet.Image{
		Type:     "image",
		Data:     base64.StdEncoding.EncodeToString(data),
		MimeType: "image/png",
	})
}

// attachClipboardImage handles an empty bracketed paste, which is how the
// terminal signals that the clipboard holds an image rather than text. When
// there is no image the pasteboard's text is inserted instead, so copying a
// spreadsheet cell or a file name still pastes; only a clipboard with neither
// reports a missing image, and repeated empty pastes report it once.
func (t *tui) attachClipboardImage() {
	data, err := clipboardImagePNG()
	if err == nil {
		t.attachImage(data)
		return
	}
	if text := clipboardText(); text != "" {
		t.insertText(text)
		return
	}
	t.noteOnce("剪贴板里没有图片")
}

// noteOnce appends a note unless the newest item already says the same thing.
func (t *tui) noteOnce(text string) {
	if n := len(t.items); n > 0 && t.items[n-1].kind == itemNote && t.items[n-1].text == text {
		return
	}
	t.items = append(t.items, item{kind: itemNote, text: text})
}

// pasteClipboard is the Ctrl+V fallback for terminals that do not turn an
// image paste into an empty bracketed paste.
func (t *tui) pasteClipboard() {
	if data, err := clipboardImagePNG(); err == nil {
		t.attachImage(data)
		return
	}
	if text := clipboardText(); text != "" {
		t.insertText(text)
		return
	}
	t.items = append(t.items, item{kind: itemNote, text: "剪贴板是空的"})
}

// attachmentLabels lays the attached-image chips out in rows of width cells.
func (t *tui) attachmentLabels(width int) []string {
	if len(t.images) == 0 || width < 1 {
		return nil
	}
	var lines []string
	cur := ""
	for i := range t.images {
		label := fmt.Sprintf("[图片 %d]", i+1)
		if cur == "" {
			cur = label
		} else if sweet.DisplayWidth(cur+" "+label) <= width {
			cur += " " + label
		} else {
			lines = append(lines, cur)
			cur = label
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// onPickerKey drives the model chooser: arrows move and change effort, typing
// filters, Enter or Tab chooses, Esc or Ctrl-C closes it.
func (t *tui) onPickerKey(k keyEvent) {
	p := &t.picker
	list := t.filteredModels()
	switch k.kind {
	case keyUp:
		if p.cursor > 0 {
			p.cursor--
		}
	case keyDown:
		if p.cursor < len(list)-1 {
			p.cursor++
		}
	case keyLeft:
		if p.levelIx > 0 {
			p.levelIx--
		}
	case keyRight:
		if p.levelIx < len(p.levels)-1 {
			p.levelIx++
		}
	case keyRune:
		p.filter += string(k.r)
		p.cursor, p.scroll = 0, 0
	case keyBackspace:
		if rs := []rune(p.filter); len(rs) > 0 {
			p.filter = string(rs[:len(rs)-1])
		}
		p.cursor, p.scroll = 0, 0
	case keyCtrlU:
		p.filter = ""
		p.cursor, p.scroll = 0, 0
	case keyEnter, keyTab:
		t.chooseModel()
	case keyEsc, keyCtrlC:
		p.open = false
	}
}

func (t *tui) filteredModels() []modelInfo {
	q := strings.ToLower(strings.TrimSpace(t.picker.filter))
	if q == "" {
		return t.picker.models
	}
	var out []modelInfo
	for _, m := range t.picker.models {
		if strings.Contains(strings.ToLower(m.Name+" "+m.ID+" "+m.Provider), q) {
			out = append(out, m)
		}
	}
	return out
}

// fetchThinkingLevels lists the effort levels the current model supports.
func (t *tui) fetchThinkingLevels() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := t.client.Call(ctx, map[string]any{"type": "get_available_thinking_levels"})
	if err != nil || !resp.Success {
		return nil
	}
	var data struct {
		Levels []string `json:"levels"`
	}
	if json.Unmarshal(resp.Data, &data) != nil {
		return nil
	}
	return data.Levels
}

// openPicker asks Pi for the models and effort levels it can switch to.
func (t *tui) openPicker() {
	t.checklistOpen = false
	t.picker = modelPicker{open: true}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if resp, err := t.client.Call(ctx, map[string]any{"type": "get_available_models"}); err == nil && resp.Success {
		var data struct {
			Models []modelInfo `json:"models"`
		}
		if json.Unmarshal(resp.Data, &data) == nil {
			t.picker.models = data.Models
		}
	}
	if len(t.picker.models) == 0 {
		t.picker.open = false
		t.items = append(t.items, item{kind: itemNote, text: "没有可用的模型"})
		return
	}
	t.picker.levels = t.fetchThinkingLevels()
	for i, l := range t.picker.levels {
		if l == t.thinking {
			t.picker.levelIx = i
		}
	}
	for i, m := range t.picker.models {
		if m.ID == t.modelID && (m.Provider == t.modelProvider || t.modelProvider == "") {
			t.picker.cursor = i
			break
		}
	}
}

// applyThinking sets one effort level on Pi and keeps the picker open, for a
// click on the effort row.
func (t *tui) applyThinking(ix int) {
	if ix < 0 || ix >= len(t.picker.levels) {
		return
	}
	t.picker.levelIx = ix
	level := t.picker.levels[ix]
	if t.client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if resp, err := t.client.Call(ctx, map[string]any{"type": "set_thinking_level", "level": level}); err == nil && resp.Success {
		t.thinking = level
		t.trace.note("thinking_changed", map[string]any{"level": level})
	}
}

// chooseModel switches Pi to the picked model and effort level.
func (t *tui) chooseModel() {
	list := t.filteredModels()
	if len(list) == 0 {
		t.picker.open = false
		return
	}
	if t.picker.cursor >= len(list) {
		t.picker.cursor = len(list) - 1
	}
	m := list[t.picker.cursor]
	desired := ""
	if len(t.picker.levels) > 0 {
		ix := t.picker.levelIx
		if ix >= len(t.picker.levels) {
			ix = len(t.picker.levels) - 1
		}
		desired = t.picker.levels[ix]
	}
	t.picker.open = false
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := t.client.Call(ctx, map[string]any{"type": "set_model", "provider": m.Provider, "modelId": m.ID})
	if err != nil || !resp.Success {
		msg := "无法切换模型"
		if err != nil {
			msg += ": " + err.Error()
		} else if resp.Error != "" {
			msg += ": " + resp.Error
		}
		t.items = append(t.items, item{kind: itemNote, text: msg})
		return
	}
	t.modelID, t.modelProvider = m.ID, m.Provider
	t.contextWindow = m.ContextWindow
	t.model = m.Name
	if t.model == "" {
		t.model = m.ID
	}
	t.trace.note("model_changed", map[string]any{"model": m.ID, "provider": m.Provider})
	if desired == "" {
		return
	}
	levels := t.fetchThinkingLevels()
	if len(levels) == 0 {
		return
	}
	level := desired
	found := false
	for _, l := range levels {
		if l == desired {
			found = true
			break
		}
	}
	if !found {
		ix := t.picker.levelIx
		if ix >= len(levels) {
			ix = len(levels) - 1
		}
		if ix < 0 {
			ix = 0
		}
		level = levels[ix]
	}
	if r, err := t.client.Call(ctx, map[string]any{"type": "set_thinking_level", "level": level}); err == nil && r.Success {
		t.thinking = level
		t.trace.note("thinking_changed", map[string]any{"level": level})
	} else {
		t.items = append(t.items, item{kind: itemNote, text: "无法设置思考强度"})
	}
}

// onMouse handles clicks, wheel scrolling, and drag-selection over the
// painted screen. Releasing a drag copies the selected text immediately, as
// Amp does; a plain click still toggles tools or opens the model picker.
func (t *tui) onMouse(k keyEvent) {
	if t.onInfoMouse(k) {
		return
	}
	if t.onAgentPickerMouse(k) {
		return
	}
	if t.onSessionPickerMouse(k) {
		return
	}
	if t.onSubagentMouse(k) {
		return
	}
	if t.picker.open {
		if k.release {
			return
		}
		list := t.filteredModels()
		switch k.button {
		case 64:
			if t.picker.cursor > 0 {
				t.picker.cursor--
			}
		case 65:
			if t.picker.cursor < len(list)-1 {
				t.picker.cursor++
			}
		case 0:
			// A click outside the panel closes it, as Amp's chooser does.
			if k.y < t.pickerTop || k.y > t.pickerBottom {
				t.picker.open = false
				return
			}
			if idx, ok := t.pickerModelRows[k.y]; ok && idx < len(list) {
				t.picker.cursor = idx
				t.chooseModel()
				return
			}
			if k.y == t.pickerEffortRow {
				for _, h := range t.pickerEffortHits {
					if k.x >= h.X1 && k.x <= h.X2 {
						t.applyThinking(h.Idx)
						return
					}
				}
			}
		}
		return
	}
	if t.checklistOpen {
		if k.release {
			return
		}
		switch k.button {
		case 64:
			t.checklistScroll--
		case 65:
			t.checklistScroll++
		case 0:
			if k.y < t.checklistTop || k.y > t.checklistBottom {
				t.checklistOpen = false
			}
		}
		t.clampChecklistScroll()
		return
	}
	if k.release && t.inputDragging {
		t.inputDragging = false
		return
	}
	if !k.release && k.button == 0 {
		if pos, ok := t.inputIndexAt(k.x, k.y); ok {
			t.clearSelection()
			t.clearCopiedNotice()
			t.clearInputSelection()
			t.inputDragging = true
			t.cursor = pos
			return
		}
	}
	if k.button&32 != 0 && k.button&3 == 0 && t.inputDragging {
		if pos, ok := t.inputIndexAt(k.x, k.y); ok {
			if !t.inputSelecting {
				t.inputSelAnchor = t.cursor
				t.inputSelecting = true
			}
			t.cursor = pos
			t.inputSelecting = t.cursor != t.inputSelAnchor
		}
		return
	}
	if k.release {
		t.finishSelection()
		return
	}
	switch k.button {
	case 64:
		t.clearSelection()
		t.clearCopiedNotice()
		t.scroll += 3
		return
	case 65:
		t.clearSelection()
		t.clearCopiedNotice()
		if t.scroll -= 3; t.scroll < 0 {
			t.scroll = 0
		}
		return
	}
	// SGR motion reports set bit 32; left-button (0) drag extends the range.
	if k.button&32 != 0 {
		if t.selecting && k.button&3 == 0 {
			p := cellPos{x: k.x, y: k.y}
			if p != t.selEnd {
				t.selEnd = p
				t.selMoved = true
				t.selActive = true
			}
		}
		return
	}
	if k.button != 0 {
		return
	}
	t.clearSelection()
	t.clearCopiedNotice()
	t.selecting = true
	t.selStart = cellPos{x: k.x, y: k.y}
	t.selEnd = t.selStart
}

func (t *tui) clearSelection() {
	t.selecting = false
	t.selActive = false
	t.selMoved = false
	t.selStart, t.selEnd = cellPos{}, cellPos{}
}

func (t *tui) clearCopiedNotice() {
	if t.statusOverride == "已复制" || t.statusOverride == "复制失败" {
		t.statusOverride = ""
	}
}

func (t *tui) clickAt(p cellPos) {
	if t.infoHit.row == p.y && p.x >= t.infoHit.x1 && p.x <= t.infoHit.x2 {
		t.infoOpen = !t.infoOpen
		return
	}
	if t.slashVisible() {
		if idx, ok := t.slashHits[p.y]; ok {
			matches := t.slashMatches()
			if idx >= 0 && idx < len(matches) {
				t.executeSlashCommand(matches[idx], "")
			}
			return
		}
	}
	if t.subagentStatusHit.row == p.y && p.x >= t.subagentStatusHit.x1 && p.x <= t.subagentStatusHit.x2 {
		t.openSubagentPanel()
		return
	}
	if t.modelHit.row == p.y && p.x >= t.modelHit.x1 && p.x <= t.modelHit.x2 {
		t.openPicker()
		return
	}
	if t.checklistHit.row == p.y && p.x >= t.checklistHit.x1 && p.x <= t.checklistHit.x2 {
		t.toggleChecklist()
		return
	}
	if t.toolRows[p.y] {
		t.expandTools = !t.expandTools
	}
}

func (t *tui) finishSelection() {
	if !t.selecting {
		return
	}
	t.selecting = false
	if t.selMoved {
		text := t.selectionText()
		if strings.TrimSpace(text) != "" {
			if err := writeClipboard(text); err != nil {
				t.statusOverride = "复制失败"
			} else {
				t.statusOverride = "已复制"
			}
			t.selActive = true
			return
		}
	}
	start := t.selStart
	t.clearSelection()
	t.clickAt(start)
}

func orderedSelection(a, b cellPos) (cellPos, cellPos) {
	if a.y > b.y || (a.y == b.y && a.x > b.x) {
		return b, a
	}
	return a, b
}

// selectionText extracts the plain text under the current drag range. Rows
// are joined with newlines and trailing blank cells are dropped.
func (t *tui) selectionText() string {
	start, end := orderedSelection(t.selStart, t.selEnd)
	if len(t.screen) == 0 {
		return ""
	}
	if start.y < 1 {
		start.y = 1
	}
	if end.y > len(t.screen)-1 {
		end.y = len(t.screen) - 1
	}
	if start.y > end.y {
		return ""
	}
	var rows []string
	leftMargin, _ := contentGeometry(t.width)
	baseFrom := leftMargin + 1
	for y := start.y; y <= end.y; y++ {
		from, to := baseFrom, t.width
		if y == start.y && start.x > from {
			from = start.x
		}
		if y == end.y {
			to = end.x
		}
		var line sweet.Line
		if y >= 0 && y < len(t.screen) {
			line = t.screen[y]
		}
		rows = append(rows, strings.TrimRight(extractLineCells(line, from, to), " "))
	}
	for len(rows) > 0 && strings.TrimSpace(rows[0]) == "" {
		rows = rows[1:]
	}
	for len(rows) > 0 && strings.TrimSpace(rows[len(rows)-1]) == "" {
		rows = rows[:len(rows)-1]
	}
	return strings.Join(rows, "\n")
}

func extractLineCells(line sweet.Line, from, to int) string {
	var b strings.Builder
	col := 1
	for _, sp := range line {
		for _, r := range sp.Text {
			rw := sweet.RuneWidth(r)
			if rw < 0 {
				rw = 0
			}
			last := col + rw - 1
			if rw == 0 {
				last = col
			}
			if last >= from && col <= to {
				b.WriteRune(r)
			}
			col += rw
		}
	}
	return b.String()
}

// highlightSelection paints the selected cell range with reverse video while
// preserving the existing style of each span.
func highlightSelection(line sweet.Line, from, to int) sweet.Line {
	var out sweet.Line
	var cur strings.Builder
	curStyle := ""
	started := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, sweet.Span{Text: cur.String(), Style: curStyle})
			cur.Reset()
		}
		started = false
	}
	col := 1
	for _, sp := range line {
		for _, r := range sp.Text {
			rw := sweet.RuneWidth(r)
			if rw < 0 {
				rw = 0
			}
			last := col + rw - 1
			if rw == 0 {
				last = col
			}
			style := sp.Style
			if last >= from && col <= to {
				if style == "" {
					style = "7"
				} else if !strings.Contains(";"+style+";", ";7;") {
					style += ";7"
				}
			}
			if started && style != curStyle {
				flush()
			}
			if !started {
				curStyle = style
				started = true
			}
			cur.WriteRune(r)
			col += rw
		}
	}
	flush()
	return out
}

func (t *tui) page() int {
	h := t.height - 5
	if h < 1 {
		h = 1
	}
	return h
}

func (t *tui) submit() {
	text := strings.TrimSpace(string(t.input))
	if text == "" && len(t.images) == 0 {
		return
	}
	if text == "" {
		text = "这张图片里是什么？"
	}
	if strings.HasPrefix(text, "/") && t.handleSlashSubmit(text) {
		return
	}
	shown := text
	if len(t.images) > 0 {
		labels := t.attachmentLabels(1000)
		shown = strings.Join(labels, " ") + " " + text
	}
	images := append([]sweet.Image(nil), t.images...)
	t.images = nil
	t.clearInputSelection()
	t.inputDragging = false
	t.input, t.cursor, t.scroll = nil, 0, 0
	if t.shouldQueuePrompt() {
		t.enqueuePrompt(text, images, shown)
		return
	}
	if t.shouldAutoCompact() {
		t.enqueuePrompt(text, images, shown)
		t.requestAutoCompaction()
		return
	}
	t.sendSubmitted(text, images, shown)
}

func (t *tui) sendSubmitted(text string, images []sweet.Image, shown string) {
	t.history = append(t.history, text)
	t.histIdx = len(t.history)
	t.items = append(t.items, item{kind: itemUser, text: shown})
	t.streamIdx, t.thinkIdx = -1, -1
	t.send(text, images, shown)
}

// beginTurn starts a new local turn after Pi has accepted a prompt or
// confirmed an idle run started (even if the local busy flag was stale).
func (t *tui) beginTurn(text string) {
	// A new task starts with a clean slate; the previous task's checklist
	// badge should not linger until the model reports a new one.
	t.applyChecklist(nil)
	reportGexiEvent("turn.start", text, t.sessionID)
	now := t.clockNow()
	t.busy = true
	t.streaming = false
	t.phase = phaseSending
	t.callingTool = ""
	t.retryAttempt = 0
	t.retryError = ""
	t.retryNoted = 0
	t.pendingError = ""
	t.aborting = false
	t.abortNoted = false
	t.parseErrorSeen = false
	t.thinkStarted = now
	t.thinkText, t.thinkBuf = "", nil
	t.thinkingTokens = 0
	t.turnBase = t.stats
	t.stats.turns++
	t.requestStarted = now
	t.resetReplyTiming()
}

func (t *tui) restoreFailedPrompt(r cmdResult) bool {
	if r.text == "" && len(r.images) == 0 {
		return false
	}
	if r.shown != "" {
		for i := len(t.items) - 1; i >= 0; i-- {
			if t.items[i].kind == itemUser && t.items[i].text == r.shown {
				t.removeItem(i)
				break
			}
		}
	}
	if len(t.history) > 0 && t.history[len(t.history)-1] == r.text {
		t.history = t.history[:len(t.history)-1]
		t.histIdx = len(t.history)
	}
	if len(t.input) > 0 && r.text != "" {
		t.input = append(t.input, '\n')
	}
	t.input = append(t.input, []rune(r.text)...)
	t.cursor = len(t.input)
	t.images = append(t.images, r.images...)
	t.scroll = 0
	t.slashInputChanged()
	return true
}

func (t *tui) send(text string, images []sweet.Image, shown string) {
	kind := "prompt"
	if t.busy {
		kind = "steer"
	} else {
		t.beginTurn(text)
	}
	t.trace.note("user_"+kind, map[string]any{"text": text, "images": len(images)})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), promptWaitTimeout())
		defer cancel()
		// Always use prompt with streamingBehavior=steer. Pi starts a run when
		// idle and queues it when running, so a stale local busy flag cannot
		// strand the message in an idle steering queue.
		resp, err := t.client.PromptWithBehavior(ctx, text, "steer", images...)
		t.responses <- cmdResult{
			kind: kind, resp: resp, err: err,
			text: text, shown: shown, images: append([]sweet.Image(nil), images...),
		}
	}()
}

func (t *tui) onResponse(r cmdResult) {
	if strings.HasPrefix(r.kind, "slash:") {
		t.onSlashResponse(r)
		return
	}
	if r.err != nil {
		if r.kind != "steer" {
			t.busy = false
			t.streaming = false
			t.phase = phaseNone
			t.callingTool = ""
			t.retryAttempt = 0
			t.retryError = ""
			t.pendingError = ""
			t.aborting = false
			t.thinkStarted = time.Time{}
			t.requestStarted = time.Time{}
			t.resetReplyTiming()
		}
		note := "错误：" + r.err.Error()
		if t.restoreFailedPrompt(r) {
			note += " · 已恢复输入"
		}
		t.items = append(t.items, item{kind: itemNote, text: note})
		return
	}
	if !r.resp.Success {
		if r.kind != "steer" {
			t.busy = false
			t.streaming = false
			t.phase = phaseNone
			t.callingTool = ""
			t.retryAttempt = 0
			t.retryError = ""
			t.pendingError = ""
			t.aborting = false
			t.thinkStarted = time.Time{}
			t.requestStarted = time.Time{}
			t.resetReplyTiming()
		}
		msg := r.resp.Error
		if msg == "" {
			msg = "Pi 拒绝了该命令"
		}
		note := "错误：" + msg
		if t.restoreFailedPrompt(r) {
			note += " · 已恢复输入"
		}
		t.items = append(t.items, item{kind: itemNote, text: note})
		return
	}
	if r.kind == "prompt" || r.kind == "steer" {
		var data struct {
			Disposition string `json:"disposition"`
		}
		disposition := ""
		if json.Unmarshal(r.resp.Data, &data) == nil {
			disposition = data.Disposition
		}
		if disposition != "" {
			t.trace.note("prompt_response", map[string]any{"kind": r.kind, "disposition": disposition})
		}
		// If Pi was already idle even though local state still looked busy,
		// prompt with steering behavior starts a new run. Bring local turn
		// state in line so it is not treated as an extension of the old turn.
		if r.kind == "steer" && disposition == "started" {
			t.beginTurn(r.text)
			t.phase = phaseWaiting
		}
		if r.kind == "prompt" && disposition == "handled" {
			t.busy = false
			t.streaming = false
			t.phase = phaseNone
			t.callingTool = ""
			t.retryAttempt = 0
			t.retryError = ""
			t.pendingError = ""
			t.aborting = false
			t.thinkStarted = time.Time{}
			t.requestStarted = time.Time{}
			t.resetReplyTiming()
			t.drainQueued()
		}
		if t.busy && t.phase == phaseSending {
			t.phase = phaseWaiting
		}
	}
}

func (t *tui) abort() {
	t.aborting = true
	t.abortNoted = false
	t.statusOverride = "正在中止"
	t.trace.note("abort", nil)
	if t.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = t.client.Abort(ctx)
	}()
}

func errorSummary(text, fallback string) string {
	s := strings.Join(strings.Fields(text), " ")
	if s == "" {
		return fallback
	}
	if r := []rune(s); len(r) > 240 {
		return string(r[:240]) + "（已截断）"
	}
	return s
}

func firstNonEmptyText(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (t *tui) addNote(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if n := len(t.items); n > 0 && t.items[n-1].kind == itemNote && t.items[n-1].text == text {
		return
	}
	t.items = append(t.items, item{kind: itemNote, text: text})
}

func (t *tui) addErrorNote(text, fallback string) {
	t.addNote("错误：" + errorSummary(text, fallback))
}

func (t *tui) addAbortNote() {
	if t.abortNoted {
		return
	}
	t.abortNoted = true
	t.addNote("已中止")
}

func (t *tui) noteRetrySuccess(attempt int) {
	if attempt <= 0 || attempt == t.retryNoted {
		return
	}
	t.retryNoted = attempt
	t.addNote(fmt.Sprintf("已重试成功（第 %d 次）", attempt))
}

func (t *tui) progressAfterRetry() {
	t.pendingError = ""
}

func (t *tui) onEvent(ev sweet.Record) {
	t.trace.event(ev)
	if ev.Type != "parse_error" {
		t.parseErrorSeen = false
	}
	switch ev.Type {
	case "agent_start":
		t.busy = true
		if t.phase == phaseSending || t.phase == phaseNone {
			t.phase = phaseWaiting
		}
	case "parse_error":
		if !t.parseErrorSeen {
			t.addErrorNote("响应解析失败，已跳过无法识别的事件", "响应解析失败")
			t.parseErrorSeen = true
		}
	case "extension_error":
		t.addErrorNote("扩展运行失败："+firstNonEmptyText(ev.Error, "未知错误"), "扩展运行失败")
	case "auto_retry_start":
		if t.busy {
			t.phase = phaseRetrying
			t.callingTool = ""
			t.retryAttempt = ev.Attempt
			if t.retryAttempt <= 0 {
				t.retryAttempt = 1
			}
			t.retryNoted = 0
			t.retryError = firstNonEmptyText(ev.ErrorMessage, t.pendingError)
			t.pendingError = ""
		}
	case "auto_retry_end":
		if t.busy {
			attempt := ev.Attempt
			if attempt <= 0 {
				attempt = t.retryAttempt
			}
			if ev.Success {
				t.noteRetrySuccess(attempt)
			} else if t.aborting {
				t.addAbortNote()
			} else {
				t.addErrorNote(firstNonEmptyText(ev.FinalError, t.retryError, t.pendingError), "模型请求重试失败")
			}
			t.retryAttempt = 0
			t.retryError = ""
			t.pendingError = ""
			if t.phase == phaseRetrying {
				t.phase = phaseWaiting
			}
		}
	case "compaction_start":
		t.startCompaction()
	case "compaction_end":
		t.finishCompaction(ev)
	case "message_start":
		var msg struct {
			Role string `json:"role"`
		}
		if json.Unmarshal(ev.Message, &msg) == nil && msg.Role == "assistant" {
			t.progressAfterRetry()
			t.streamIdx, t.thinkIdx = -1, -1
			t.thinkText, t.thinkBuf = "", nil
			t.thinkingTokens = 0
			t.thinkCJK, t.thinkOther = 0, 0
			t.streaming = false
			t.phase = phaseWaiting
			t.callingTool = ""
			if t.busy && t.requestStarted.IsZero() {
				t.requestStarted = t.clockNow()
			}
			t.resetReplyTiming()
		}
	case "message_update":
		if ev.Usage != nil && ev.Usage.TotalTokens > 0 {
			t.tokens = ev.Usage.TotalTokens
		}
		a := ev.AssistantMessageEvent
		if a != nil {
			now := t.clockNow()
			if !t.requestStarted.IsZero() && t.firstTokenAt.IsZero() &&
				(a.Type == "thinking_start" || a.Type == "thinking_delta" || a.Type == "text_delta" || a.Type == "toolcall_start" || a.Type == "toolcall_delta") {
				t.firstTokenAt = now
			}
			if !t.requestStarted.IsZero() {
				if t.firstReasoningAt.IsZero() && (a.Type == "thinking_start" || a.Type == "thinking_delta") {
					t.firstReasoningAt = now
				}
				if t.firstTextAt.IsZero() && a.Type == "text_delta" && a.Delta != "" {
					t.firstTextAt = now
				}
				if a.Delta != "" && (a.Type == "thinking_delta" || a.Type == "text_delta" || a.Type == "toolcall_delta") {
					t.streamBytes += len(a.Delta)
					t.streamMarks = append(t.streamMarks, streamMark{at: now, length: t.streamBytes})
				}
			}
			switch a.Type {
			case "thinking_start":
				t.thinkIdx = -1
				t.thinkText, t.thinkBuf = "", nil
				t.thinkingTokens = 0
				t.thinkCJK, t.thinkOther = 0, 0
				t.streaming = false
				t.phase = phaseThinking
				t.callingTool = ""
				t.progressAfterRetry()
			case "thinking_delta":
				if a.Delta != "" {
					t.streaming = false
					t.phase = phaseThinking
					t.callingTool = ""
					t.progressAfterRetry()
					t.appendThinking(a.Delta)
				}
			case "thinking_end":
				if a.Content != "" {
					t.thinkText, t.thinkBuf = a.Content, nil
					t.recountThinking(a.Content)
				}
			case "text_delta":
				if a.Delta != "" {
					t.streaming = true
					t.phase = phaseAnswering
					t.callingTool = ""
					t.progressAfterRetry()
					t.appendDelta(a.Delta)
				}
			case "toolcall_start":
				t.phase = phaseCallingTool
				t.callingTool = a.ToolName
				t.progressAfterRetry()
			case "toolcall_delta":
				t.phase = phaseCallingTool
				if a.ToolName != "" {
					t.callingTool = a.ToolName
				}
				t.progressAfterRetry()
			case "retry":
				t.phase = phaseRetrying
				t.callingTool = ""
				t.retryAttempt = a.Attempt
				if t.retryAttempt <= 0 {
					t.retryAttempt = 1
				}
				t.retryNoted = 0
				t.retryError = a.Reason
				t.pendingError = ""
			}
		}
		// Streaming deltas carry zeroed usage. Only calibrate to a positive
		// provider reasoning count once the delta stream has stopped, so the
		// live estimate never jumps or disappears mid-thought.
		if ev.Usage != nil && ev.Usage.Reasoning != nil && *ev.Usage.Reasoning > 0 &&
			(a == nil || a.Type != "thinking_delta") {
			t.thinkingTokens = *ev.Usage.Reasoning
		}
	case "message_end":
		var msg struct {
			Role         string `json:"role"`
			StopReason   string `json:"stopReason"`
			ErrorMessage string `json:"errorMessage"`
			Content      []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
			} `json:"content"`
			Usage *sweet.Usage `json:"usage"`
		}
		if json.Unmarshal(ev.Message, &msg) != nil || msg.Role != "assistant" {
			return
		}
		t.streaming = false
		if msg.StopReason != "error" && msg.StopReason != "aborted" && t.retryAttempt > 0 {
			t.noteRetrySuccess(t.retryAttempt)
			t.retryAttempt = 0
			t.retryError = ""
		}
		if msg.Usage != nil && msg.Usage.TotalTokens > 0 {
			t.tokens = msg.Usage.TotalTokens
		}
		if msg.StopReason != "aborted" && msg.StopReason != "error" {
			if n := contextTokenCount(msg.Usage); n > 0 {
				t.contextTokens = n
				t.contextKnown = true
			}
		}
		t.finishLLMStep(msg.Usage, msg.StopReason != "aborted" && msg.StopReason != "error")
		var textB, thinkB strings.Builder
		hasToolCall := false
		for _, c := range msg.Content {
			switch c.Type {
			case "text":
				textB.WriteString(c.Text)
			case "thinking":
				thinkB.WriteString(c.Thinking)
			case "toolCall":
				hasToolCall = true
			}
		}
		text, think := textB.String(), thinkB.String()
		if strings.TrimSpace(text) != "" {
			t.lastAnswer = text
		}
		// Thinking stays out of the transcript; the input box shows its token
		// count next to the Thinking timer, as Amp does. Prefer the provider's
		// reasoning breakdown, then the streamed estimate, and only clear the
		// count when this step really had no thinking.
		reasoning := 0
		if msg.Usage != nil && msg.Usage.Reasoning != nil {
			reasoning = *msg.Usage.Reasoning
		}
		switch {
		case strings.TrimSpace(think) != "":
			if reasoning > 0 {
				t.thinkingTokens = reasoning
			} else {
				t.thinkingTokens = estimateTokens(think)
			}
		case reasoning > 0:
			t.thinkingTokens = reasoning
		}
		t.thinkText, t.thinkBuf = "", nil
		t.thinkCJK, t.thinkOther = 0, 0
		idx := t.streamingAssistant()
		if idx >= 0 {
			t.items[idx].mdCache = sweet.MarkdownCache{}
			t.items[idx].textBuf = nil
		}
		if strings.TrimSpace(text) != "" {
			conclusion := msg.StopReason == "stop" && !hasToolCall
			if idx >= 0 {
				t.items[idx].text = text
				t.items[idx].conclusion = conclusion
			} else {
				t.items = append(t.items, item{kind: itemAssistant, text: text, conclusion: conclusion})
			}
		} else if idx >= 0 && strings.TrimSpace(t.items[idx].text) == "" {
			// Whitespace-only text before a tool call is not an answer; drop
			// it so it does not leave an empty gap or split tool groups.
			t.removeItem(idx)
		}
		t.streamIdx, t.thinkIdx = -1, -1
		t.maybeSpillTranscript()
		switch msg.StopReason {
		case "aborted":
			if t.aborting {
				t.addAbortNote()
			} else {
				t.addNote("已中止")
			}
			t.pendingError = ""
			t.retryAttempt = 0
			t.retryError = ""
		case "error":
			if t.aborting {
				t.addAbortNote()
				t.pendingError = ""
			} else {
				// Pi emits the failed attempt's message_end before the retry
				// decision, so hold it until settle or a final retry failure.
				t.pendingError = errorSummary(msg.ErrorMessage, "模型返回错误")
			}
		case "length":
			t.addNote("回答达到长度上限，可能不完整")
			t.pendingError = ""
		case "stop":
			if strings.TrimSpace(text) == "" && !hasToolCall {
				t.addNote("模型未返回内容")
			}
			t.pendingError = ""
		case "toolUse", "tool_use", "toolCall", "tool_call", "":
			t.pendingError = ""
		default:
			t.addNote("模型异常结束：" + errorSummary(msg.StopReason, "未知原因"))
			t.pendingError = ""
		}
		if msg.StopReason == "stop" && !hasToolCall {
			// The turn ended normally without a final checklist update; close
			// out any stale pending items instead of leaving 0/4 on the badge.
			t.completeChecklist()
		}
		if hasToolCall {
			t.phase = phaseNextStep
		}
	case "tool_execution_start":
		t.streamIdx, t.thinkIdx = -1, -1
		t.streaming = false
		t.phase = phaseWaiting
		t.callingTool = ""
		t.progressAfterRetry()
		if ev.EffectiveParentToolCallID() != "" {
			// Sweet exposes tools through codemode by default, so the checklist
			// normally arrives as a nested call. Like the top-level form it
			// updates the badge and popup only, never the transcript.
			if ev.ToolName == "checklist" {
				return
			}
			// Nested calls (codemode's bash, a subagent workflow's launches)
			// belong to their parent's tool line, not a new transcript group.
			t.noteNestedTool(ev)
			t.startNestedTool(ev)
			return
		}
		if t.toolStarts == nil {
			t.toolStarts = map[string]time.Time{}
		}
		now := t.clockNow()
		if ev.ToolCallID != "" {
			t.toolStarts[ev.ToolCallID] = now
		}
		if ev.ToolName == "checklist" {
			// The checklist is shown as the composer badge and popup, not as
			// a transcript step.
			return
		}
		call := toolCall{
			name: ev.ToolName, args: briefArgs(ev.Args), toolID: ev.ToolCallID,
			running: true, setup: ev.ToolName == "bash" && isSetupCommand(commandFromArgs(ev.Args)),
			started: now, ops: opsFromToolArgs(ev.ToolName, ev.Args),
		}
		if ev.ToolName == "subagent" {
			startSubagentCall(&call, ev.Args)
		}
		if n := len(t.items); n > 0 && t.items[n-1].kind == itemToolGroup {
			t.items[n-1].tools = append(t.items[n-1].tools, call)
		} else {
			t.items = append(t.items, item{kind: itemToolGroup, tools: []toolCall{call}})
		}
	case "tool_execution_update":
		if ev.EffectiveParentToolCallID() != "" {
			return
		}
		if tc := t.findToolCall(ev.ToolCallID); tc != nil && tc.name == "subagent" {
			tc.applySubagentUpdate(ev.PartialResult)
		}
	case "tool_execution_end":
		if ev.ToolName == "checklist" {
			if !ev.IsError {
				if items, ok := parseChecklistPayload(ev.Result); ok {
					t.applyChecklist(items)
				}
			}
			if ev.EffectiveParentToolCallID() != "" {
				t.afterToolEnd()
				return
			}
		}
		if ev.EffectiveParentToolCallID() != "" {
			t.finishNestedTool(ev)
			t.afterToolEnd()
			return
		}
		now := t.clockNow()
		var toolDuration time.Duration
		if start, ok := t.toolStarts[ev.ToolCallID]; ok {
			if d := now.Sub(start); d > 0 {
				toolDuration = d
				t.stats.toolTime += d
			}
			delete(t.toolStarts, ev.ToolCallID)
		} else if ev.DurationMs > 0 {
			toolDuration = time.Duration(ev.DurationMs) * time.Millisecond
		}
		for i := len(t.items) - 1; i >= 0; i-- {
			if t.items[i].kind != itemToolGroup {
				continue
			}
			for j := range t.items[i].tools {
				tc := &t.items[i].tools[j]
				if tc.toolID != ev.ToolCallID {
					continue
				}
				tc.running = false
				tc.err = ev.IsError
				tc.ended = now
				if ev.DurationMs > 0 {
					tc.durationMs = ev.DurationMs
				}
				if tc.setup && toolDuration > 0 {
					t.stats.setupTime += toolDuration
					t.stats.setupCalls++
				}
				if tc.name == "subagent" {
					tc.finishSubagentCall(ev.Result)
				}
			}
		}
		if t.busy && !t.toolRunning() && t.requestStarted.IsZero() {
			t.requestStarted = now
			t.resetReplyTiming()
		}
		t.afterToolEnd()
	case "extension_ui_request":
		switch ev.Method {
		case "set_editor_text":
			// A successful session tree navigation emits this with the text
			// to put back in the editor; the prompt command completes next.
			t.treeNavReady = true
			t.treeNavText = ev.Text
			t.setSessionDraft(ev.Text)
		case "notify":
			if text := ev.UIText(); text != "" {
				t.items = append(t.items, item{kind: itemNote, text: text})
			}
		case "select", "confirm", "input", "editor":
			title := ev.Title
			if msg := ev.UIText(); msg != "" {
				title = strings.TrimSpace(title + ": " + msg)
			}
			if title == "" {
				title = ev.Method
			}
			t.items = append(t.items, item{kind: itemNote, text: title + "（已取消）"})
			_ = t.client.AnswerExtension(ev.ID, map[string]any{"cancelled": true})
		}
	case "agent_settled":
		if t.pendingError != "" {
			t.addErrorNote(t.pendingError, "模型返回错误")
			t.pendingError = ""
		}
		if t.aborting {
			t.addAbortNote()
		}
		reportGexiEvent("turn.end", t.lastAnswer, t.sessionID)
		t.lastAnswer = ""
		now := t.clockNow()
		d := diffStats(t.stats, t.turnBase)
		if d.steps > 0 || d.llmTime > 0 || d.toolTime > 0 {
			total := time.Duration(0)
			if !t.thinkStarted.IsZero() {
				if span := now.Sub(t.thinkStarted); span > 0 {
					total = span
				}
			}
			if total == 0 {
				total = d.llmTime + d.toolTime
			}
			t.stats.totalTime += total
			d.totalTime = total
			t.trace.note("turn_end", map[string]any{
				"turns":           d.turns,
				"steps":           d.steps,
				"total_ms":        d.totalTime.Milliseconds(),
				"llm_ms":          d.llmTime.Milliseconds(),
				"tool_ms":         d.toolTime.Milliseconds(),
				"setup_ms":        d.setupTime.Milliseconds(),
				"setup_calls":     d.setupCalls,
				"ttft_steps":      d.ttftSteps,
				"ttft_ms":         d.ttftTime.Milliseconds(),
				"decode_ms":       d.decodeTime.Milliseconds(),
				"decode_tokens":   d.decodeTokens,
				"tokens":          t.tokens,
				"thinking_tokens": t.thinkingTokens,
			})
			t.items = append(t.items, item{kind: itemNote, text: turnSummary(d)})
		}
		t.busy = false
		t.streaming = false
		t.statusOverride = ""
		t.phase = phaseNone
		t.callingTool = ""
		t.retryAttempt = 0
		t.retryError = ""
		t.retryNoted = 0
		t.pendingError = ""
		t.aborting = false
		t.abortNoted = false
		t.parseErrorSeen = false
		t.thinkStarted = time.Time{}
		t.requestStarted = time.Time{}
		t.resetReplyTiming()
		t.toolStarts = map[string]time.Time{}
		t.nestedStarts = map[string]nestedToolStart{}
		t.streamIdx, t.thinkIdx = -1, -1
		t.drainQueued()
	}
}

// resetReplyTiming clears the per-request timing Sweet uses for speed.
func (t *tui) resetReplyTiming() {
	t.firstTokenAt = time.Time{}
	t.firstReasoningAt = time.Time{}
	t.firstTextAt = time.Time{}
	t.streamMarks = t.streamMarks[:0]
	t.streamBytes = 0
}

// finishLLMStep records one completed model call in the session statistics.
func (t *tui) finishLLMStep(usage *sweet.Usage, recordSpeed bool) {
	now := t.clockNow()
	if !t.requestStarted.IsZero() {
		d := now.Sub(t.requestStarted)
		if d < 0 {
			d = 0
		}
		t.stats.llmTime += d
		if !t.firstTokenAt.IsZero() {
			ttft := t.firstTokenAt.Sub(t.requestStarted)
			if ttft < 0 {
				ttft = 0
			}
			t.stats.ttftTime += ttft
			t.stats.ttftSteps++
			if usage != nil && usage.Output > 0 {
				if dec := now.Sub(t.firstTokenAt); dec > 0 {
					t.stats.decodeTime += dec
					t.stats.decodeTokens += usage.Output
					if recordSpeed {
						reasoning := 0
						if usage.Reasoning != nil && *usage.Reasoning > 0 {
							reasoning = *usage.Reasoning
						}
						tm := replyTiming{
							Total:      d,
							FirstToken: ttft,
							Flow:       contentFlow(t.streamMarks),
						}
						if !t.firstReasoningAt.IsZero() {
							tm.FirstReasoning = t.firstReasoningAt.Sub(t.requestStarted)
							if tm.FirstReasoning < 0 {
								tm.FirstReasoning = 0
							}
						}
						if !t.firstTextAt.IsZero() {
							tm.FirstText = t.firstTextAt.Sub(t.requestStarted)
							if tm.FirstText < 0 {
								tm.FirstText = 0
							}
						}
						if speed, ok := measuredReplySpeed(usage.Output, reasoning, tm); ok {
							t.stats.speedSamples = append(t.stats.speedSamples, speed)
						}
					}
				}
			}
		}
	}
	t.stats.steps++
	t.requestStarted = time.Time{}
	t.resetReplyTiming()
}

func diffStats(a, b sessionStats) sessionStats {
	return sessionStats{
		turns:        a.turns - b.turns,
		totalTime:    a.totalTime - b.totalTime,
		steps:        a.steps - b.steps,
		llmTime:      a.llmTime - b.llmTime,
		toolTime:     a.toolTime - b.toolTime,
		setupTime:    a.setupTime - b.setupTime,
		setupCalls:   a.setupCalls - b.setupCalls,
		ttftTime:     a.ttftTime - b.ttftTime,
		ttftSteps:    a.ttftSteps - b.ttftSteps,
		decodeTime:   a.decodeTime - b.decodeTime,
		decodeTokens: a.decodeTokens - b.decodeTokens,
		speedSamples: diffSpeedSamples(a.speedSamples, b.speedSamples),
	}
}

func formatStatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1f秒", d.Seconds())
	}
	total := int((d + 500*time.Millisecond) / time.Second)
	return fmt.Sprintf("%d分%02d秒", total/60, total%60)
}

func decodeSpeed(s sessionStats) string {
	speed, ok := medianSpeed(s.speedSamples)
	if !ok {
		return "—"
	}
	switch {
	case speed < 999.5:
		return fmt.Sprintf("%.1f词元/秒", speed)
	case speed < 99950:
		return fmt.Sprintf("%.1fK词元/秒", speed/1000)
	default:
		return fmt.Sprintf("%.0fK词元/秒", speed/1000)
	}
}

func firstTokenAvg(s sessionStats) string {
	if s.ttftSteps <= 0 {
		return "—"
	}
	return formatStatDuration(s.ttftTime / time.Duration(s.ttftSteps))
}

// turnSummary is the compact timing note added after a turn settles. It
// leads with the wall-clock total so the per-stage sums are not mistaken for it.
func turnSummary(s sessionStats) string {
	prefix := "本轮用时："
	if s.totalTime > 0 {
		prefix = "本轮总耗时：" + formatStatDuration(s.totalTime) + " · "
	}
	parts := []string{"模型 " + formatStatDuration(s.llmTime)}
	if s.toolTime > 0 {
		parts = append(parts, "工具 "+formatStatDuration(s.toolTime))
	}
	if s.setupTime > 0 {
		parts = append(parts, "环境准备 "+formatStatDuration(s.setupTime))
	}
	if s.ttftSteps > 0 {
		parts = append(parts, "首字延迟 "+firstTokenAvg(s))
	}
	if sp := decodeSpeed(s); sp != "—" {
		parts = append(parts, "输出速度 "+sp)
	}
	return prefix + strings.Join(parts, " · ")
}

// setupStat is the stats-panel value for install/download setup time.
func setupStat(s sessionStats) string {
	if s.setupTime <= 0 && s.setupCalls == 0 {
		return "—"
	}
	if s.setupCalls > 0 {
		return fmt.Sprintf("%s · %d 次调用", formatStatDuration(s.setupTime), s.setupCalls)
	}
	return formatStatDuration(s.setupTime)
}

func (t *tui) appendDelta(delta string) {
	idx := t.streamingAssistant()
	if idx < 0 {
		buf := &strings.Builder{}
		buf.Grow(len(delta))
		buf.WriteString(delta)
		t.items = append(t.items, item{kind: itemAssistant, text: delta, textBuf: buf})
		t.streamIdx = len(t.items) - 1
		return
	}
	it := &t.items[idx]
	if it.textBuf == nil {
		it.textBuf = &strings.Builder{}
		it.textBuf.Grow(len(it.text) + len(delta))
		it.textBuf.WriteString(it.text)
	}
	it.textBuf.WriteString(delta)
	it.text = it.textBuf.String()
}

func (t *tui) streamingAssistant() int {
	if t.streamIdx >= 0 && t.streamIdx < len(t.items) && t.items[t.streamIdx].kind == itemAssistant {
		return t.streamIdx
	}
	return -1
}

func (t *tui) appendThinking(delta string) {
	if delta == "" {
		return
	}
	if t.thinkBuf == nil {
		t.thinkBuf = &strings.Builder{}
		t.thinkBuf.WriteString(t.thinkText)
	}
	t.thinkBuf.WriteString(delta)
	t.thinkText = t.thinkBuf.String()
	// Update the estimate on every delta so the live count grows with the
	// thought instead of freezing at the first token until final usage lands.
	for _, r := range delta {
		if r >= 0x2E80 {
			t.thinkCJK++
		} else {
			t.thinkOther++
		}
	}
	t.thinkingTokens = t.thinkCJK + (t.thinkOther+3)/4
}

// recountThinking replaces the running estimate after the whole thinking
// block arrives, keeping it consistent with estimateTokens.
func (t *tui) recountThinking(text string) {
	cjk, other := 0, 0
	for _, r := range text {
		if r >= 0x2E80 {
			cjk++
		} else {
			other++
		}
	}
	t.thinkCJK, t.thinkOther = cjk, other
	t.thinkingTokens = cjk + (other+3)/4
}

// removeItem drops one item and keeps the streaming indices pointing at the
// same items when they sit after it.
func (t *tui) removeItem(idx int) {
	t.items = append(t.items[:idx], t.items[idx+1:]...)
	if t.streamIdx > idx {
		t.streamIdx--
	}
	if t.thinkIdx > idx {
		t.thinkIdx--
	}
	if t.streamIdx == idx {
		t.streamIdx = -1
	}
	if t.thinkIdx == idx {
		t.thinkIdx = -1
	}
}

func (t *tui) clockNow() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

// afterToolEnd moves to the next-step phase once no tool is still running.
func (t *tui) afterToolEnd() {
	if t.busy && !t.toolRunning() && len(t.nestedStarts) == 0 {
		t.phase = phaseNextStep
		t.callingTool = ""
	}
}

func (t *tui) toolRunning() bool {
	for _, it := range t.items {
		if it.kind != itemToolGroup {
			continue
		}
		for _, tool := range it.tools {
			if tool.running {
				return true
			}
		}
	}
	return false
}

// findToolCall returns the live tool call with id, or nil.
func (t *tui) findToolCall(id string) *toolCall {
	if id == "" {
		return nil
	}
	for i := len(t.items) - 1; i >= 0; i-- {
		if t.items[i].kind != itemToolGroup {
			continue
		}
		for j := range t.items[i].tools {
			if t.items[i].tools[j].toolID == id {
				return &t.items[i].tools[j]
			}
		}
	}
	return nil
}

// noteNestedTool records a tool invoked through parent (codemode's bash, a
// workflow's subagent_launch) on the parent call and its summary operations.
// The first nested event replaces the up-front script parse with exact args.
func (t *tui) noteNestedTool(ev sweet.Record) {
	tc := t.findToolCall(ev.EffectiveParentToolCallID())
	if tc == nil || ev.ToolName == "" {
		return
	}
	tc.children = append(tc.children, ev.ToolName)
	if !tc.opsLive {
		tc.ops = nil
		tc.opsLive = true
	}
	tc.ops = append(tc.ops, opFromArgsJSON(ev.ToolName, ev.Args))
}

// startNestedTool tracks a nested call's start, name and whether it is setup
// work so the status line can name it and setup time can be counted.
func (t *tui) startNestedTool(ev sweet.Record) {
	if ev.ToolCallID == "" {
		return
	}
	if t.nestedStarts == nil {
		t.nestedStarts = map[string]nestedToolStart{}
	}
	t.nestedStarts[ev.ToolCallID] = nestedToolStart{
		name:    ev.ToolName,
		started: t.clockNow(),
		setup:   ev.ToolName == "bash" && isSetupCommand(commandFromArgs(ev.Args)),
	}
}

// finishNestedTool removes a nested call and adds its time to setup stats when
// it was an install/download command.
func (t *tui) finishNestedTool(ev sweet.Record) {
	if t.nestedStarts == nil {
		return
	}
	st, ok := t.nestedStarts[ev.ToolCallID]
	if !ok {
		return
	}
	delete(t.nestedStarts, ev.ToolCallID)
	if !st.setup {
		return
	}
	d := t.clockNow().Sub(st.started)
	if ev.DurationMs > 0 {
		d = time.Duration(ev.DurationMs) * time.Millisecond
	}
	if d > 0 {
		t.stats.setupTime += d
		t.stats.setupCalls++
	}
}

// runningSubagents counts subagent calls still running and names the first
// one, so the input box can say what is taking the time.
func (t *tui) runningSubagents() (int, string) {
	count := 0
	first := ""
	for _, it := range t.items {
		if it.kind != itemToolGroup {
			continue
		}
		for _, tool := range it.tools {
			if !tool.running || tool.name != "subagent" {
				continue
			}
			count++
			if first == "" && len(tool.subagents) > 0 {
				first = tool.subagents[0].Agent
			}
		}
	}
	return count, first
}

func (t *tui) status() string {
	if t.statusOverride != "" {
		return t.statusOverride
	}
	if !t.busy {
		return ""
	}
	tools := t.toolRunning() || len(t.nestedStarts) > 0
	var status string
	if tools {
		status = t.runningToolStatus()
		if n, first := t.runningSubagents(); n > 0 {
			if n == 1 {
				if first == "" {
					status = "子代理"
				} else {
					status = "子代理 " + first
				}
			} else {
				status = fmt.Sprintf("子代理 %d 个", n)
			}
		}
	} else {
		switch t.phase {
		case phaseSending:
			status = "正在发送"
		case phaseWaiting:
			status = "正在等待模型响应"
		case phaseThinking:
			status = "正在思考"
		case phaseAnswering:
			status = "正在回答"
		case phaseCallingTool:
			if name := strings.TrimSpace(t.callingTool); name != "" {
				status = "正在调用 " + name
			} else {
				status = "正在调用工具"
			}
		case phaseNextStep:
			status = "正在思考下一步"
		case phaseRetrying:
			if t.retryAttempt > 0 {
				status = fmt.Sprintf("正在重试（第 %d 次）", t.retryAttempt)
			} else {
				status = "正在重试"
			}
		default:
			if t.streaming {
				status = "正在回答"
			} else {
				status = "正在思考"
			}
		}
	}
	showThinkingTokens := status == "正在思考" || status == "正在回答"
	if !t.thinkStarted.IsZero() {
		d := t.clockNow().Sub(t.thinkStarted)
		if d < 0 {
			d = 0
		}
		secs := int(d / time.Second)
		if secs < 60 {
			status += fmt.Sprintf(" · %d秒", secs)
		} else {
			status += fmt.Sprintf(" · %d分%02d秒", secs/60, secs%60)
		}
	}
	if showThinkingTokens && t.thinkingTokens > 0 {
		status += " · " + formatCount(t.thinkingTokens) + " 词元"
	}
	return status
}

// runningToolStatus names the tool that is actually taking the time, preferring
// a nested call (codemode's bash) over the enclosing codemode script.
func (t *tui) runningToolStatus() string {
	if len(t.nestedStarts) > 0 {
		var latest nestedToolStart
		found := false
		for _, st := range t.nestedStarts {
			if !found || st.started.After(latest.started) {
				latest, found = st, true
			}
		}
		if found && latest.name != "" {
			status := "正在运行 " + latest.name
			if latest.setup {
				status += "（环境准备）"
			}
			return status
		}
	}
	var running []toolCall
	for _, it := range t.items {
		if it.kind != itemToolGroup {
			continue
		}
		for _, tool := range it.tools {
			if tool.running {
				running = append(running, tool)
			}
		}
	}
	if len(running) == 1 {
		name := running[0].name
		if name == "codemode" && len(running[0].children) > 0 {
			name += ": " + running[0].children[len(running[0].children)-1]
		}
		status := "正在运行 " + name
		if running[0].setup {
			status += "（环境准备）"
		}
		return status
	}
	if len(running) > 1 {
		return fmt.Sprintf("正在运行 %d 个工具", len(running))
	}
	return "正在运行工具"
}

func (it *item) render(width int, expandTools bool) []sweet.Line {
	return it.renderWithText(width, expandTools, it.text, it.textKey(), true)
}

func (it *item) renderWithText(width int, expandTools bool, text, key string, keep bool) []sweet.Line {
	switch it.kind {
	case itemUser:
		if keep && it.lines != nil && it.cacheW == width && it.cacheFor == key {
			return it.lines
		}
		bar := []sweet.Span{{Text: "│ ", Style: "36"}}
		lines := sweet.WrapText(text, bar, bar, width, "")
		if keep {
			it.rememberLines(lines)
			it.cacheW, it.cacheFor = width, key
		}
		return lines
	case itemAssistant:
		if keep && it.lines != nil && it.cacheW == width && it.cacheFor == key {
			return it.lines
		}
		var lines []sweet.Line
		if keep {
			lines = it.mdCache.Render(text, width)
		} else {
			var cache sweet.MarkdownCache
			lines = cache.Render(text, width)
		}
		if keep {
			it.rememberLines(lines)
			it.cacheW, it.cacheFor = width, key
		}
		return lines
	case itemThinking:
		tokenKey := "thinking:" + formatCount(it.thinkingTokens)
		if keep && it.lines != nil && it.cacheW == width && it.cacheFor == tokenKey {
			return it.lines
		}
		label := "正在思考"
		if it.thinkingTokens > 0 {
			label = "正在思考 " + formatCount(it.thinkingTokens) + " 词元"
		}
		lines := sweet.WrapText(label, []sweet.Span{{Text: "✻ ", Style: "2"}}, []sweet.Span{{Text: "  ", Style: "2"}}, width, "2")
		if keep {
			it.rememberLines(lines)
			it.cacheW, it.cacheFor = width, tokenKey
		}
		return lines
	case itemToolGroup:
		if len(it.tools) == 0 {
			return nil
		}
		running, failed := 0, 0
		for _, tool := range it.tools {
			if tool.running {
				running++
			}
			if tool.err {
				failed++
			}
		}
		marker, markerStyle := "✓", "32"
		if running > 0 {
			marker, markerStyle = "●", "36"
		} else if failed > 0 {
			marker, markerStyle = "✗", "31"
		}
		summary := toolGroupTitle(it.tools)
		if failed > 0 {
			summary += fmt.Sprintf("（%d 个失败）", failed)
		}
		if maxSummary := width - 4; maxSummary > 0 {
			summary = truncateDisplay(summary, maxSummary)
		}
		arrow := "▸"
		if expandTools {
			arrow = "▾"
		}
		primary, rest := summary, ""
		if i := strings.Index(summary, "，"); i >= 0 {
			primary, rest = summary[:i+len("，")], summary[i+len("，"):]
		}
		line := sweet.Line{{Text: marker + " ", Style: markerStyle}, {Text: primary, Style: "1"}}
		if rest != "" {
			line = append(line, summaryDetailSpans(rest)...)
		}
		line = append(line, sweet.Span{Text: " " + arrow, Style: "2"})
		out := []sweet.Line{line}
		if expandTools {
			for _, tool := range it.tools {
				out = append(out, tool.renderExpanded(width)...)
			}
		} else if allSubagentTools(it.tools) {
			if digest := subagentGroupDigest(it.tools, width); digest != "" {
				out = append(out, sweet.Line{{Text: "  ", Style: "2"}, {Text: digest, Style: "2"}})
			}
		}
		return out
	case itemNote:
		if keep && it.lines != nil && it.cacheW == width && it.cacheFor == key {
			return it.lines
		}
		lines := sweet.WrapText(text, []sweet.Span{{Text: "· ", Style: "2"}}, []sweet.Span{{Text: "  ", Style: "2"}}, width, "2")
		if keep {
			it.rememberLines(lines)
			it.cacheW, it.cacheFor = width, key
		}
		return lines
	}
	return nil
}

// conclusionDivider is the dim rule drawn above a turn's final answer when
// the answer follows progress updates or tool calls. It spans the transcript's
// full content width so it lines up with the TUI edges.
func conclusionDivider(width int) sweet.Line {
	n := width
	if n < 1 {
		n = 1
	}
	return sweet.Line{{Text: strings.Repeat("─", n), Style: "2"}}
}

// summaryDetailSpans renders the secondary half of the tool summary dim,
// keeping added/removed line counts in the Gexi diff colors.
func summaryDetailSpans(s string) []sweet.Span {
	var out []sweet.Span
	start := 0
	flush := func(end int) {
		if end > start {
			out = append(out, sweet.Span{Text: s[start:end], Style: "2"})
		}
	}
	for i := 0; i < len(s); i++ {
		if (s[i] == '+' || s[i] == '-') && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' {
			j := i + 1
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			flush(i)
			style := "32"
			if s[i] == '-' {
				style = "31"
			}
			out = append(out, sweet.Span{Text: s[i:j], Style: style})
			start = j
			i = j - 1
		}
	}
	flush(len(s))
	return out
}

func (t *tui) draw() {
	if out := t.renderNext(); out != "" {
		fmt.Print(out)
	}
}

func (t *tui) buildFrame() *frameOutput {
	w, h := t.width, t.height
	if w <= 0 || h <= 0 {
		t.size()
		w, h = t.width, t.height
	}
	if w < 24 || h < 6 {
		return nil
	}
	t.maybeLoadOlderHistory()
	left, contentW := contentGeometry(w)
	// The composer is one framed field: a border on each side, one cell of
	// padding, then the wrapped input.
	innerW := contentW - 4
	if innerW < 1 {
		innerW = 1
	}
	inputW := innerW
	if inputW < 1 {
		inputW = 1
	}
	inputLines, inputWinStart, cursorRowInInput, cursorColInInput := inputWindow(t.input, inputW, t.cursor, 3)
	t.inputWinStart = inputWinStart
	attachments := t.attachmentLabels(inputW)
	queuedLines := t.queuedPromptLines(innerW)
	// Attached images sit at the input box's bottom-left, in rows below the
	// input rather than above it; the input grows upward from them.
	attachBottom := h - 1
	attachTop := attachBottom - len(attachments) + 1
	inputBottom := attachTop - 1
	inputTop := inputBottom - len(inputLines) + 1
	queueTop := inputTop - len(queuedLines)
	boxTop := queueTop - 1
	contentBottom := boxTop - 1 - contentGapY
	panel := t.pickerLines(contentW)
	if t.agentPicker.open {
		panel = t.agentPickerLines(contentW)
	}
	if t.infoOpen {
		panel = t.infoLines(contentW)
	}
	if t.statsOpen {
		panel = t.statsLines(contentW)
	}
	if t.checklistOpen {
		panel = t.checklistLines(contentW, contentBottom)
	}
	if t.subagentOpen {
		panel = t.subagentLines(contentW, contentBottom)
	}
	if t.sessionPicker.open {
		panel = t.sessionPickerLines(contentW, contentBottom)
	}
	showingSlash := false
	if len(panel) == 0 && t.slashVisible() {
		panel = t.slashLines(contentW)
		showingSlash = len(panel) > 0
	}
	panelH := len(panel)
	panelTop := 0
	transTop := 1
	transBottom := contentBottom
	if panelH > 0 {
		panelBottom := contentBottom
		panelTop = panelBottom - panelH + 1
		if panelTop < transTop {
			panelTop = transTop
		}
		transBottom = panelTop - 1 - contentGapY
	}
	if transBottom < transTop {
		transBottom = transTop
	}
	transH := transBottom - transTop + 1
	if transH < 1 {
		transH = 1
	}

	layout := t.frameLayout[:0]
	total := 0
	hadProcess := false
	for i := range t.items {
		it := &t.items[i]
		if it.kind == itemUser {
			hadProcess = false
		}
		if it.kind == itemToolGroup {
			hadProcess = true
			if !t.showTools {
				continue
			}
		}
		h := t.itemHeight(it, i, contentW, t.expandTools)
		if h == 0 {
			continue
		}
		entry := frameEntry{idx: i, start: total, h: h, isTool: it.kind == itemToolGroup}
		if total > 0 {
			entry.hasGap = true
			total += contentGapY
		}
		if it.kind == itemAssistant {
			if it.conclusion && hadProcess {
				entry.hasDivider = true
				total += 1 + contentGapY
			}
			hadProcess = true
		}
		entry.displayStart = total
		total += h
		layout = append(layout, entry)
	}
	t.frameLayout = layout
	loadingLine := t.turnLoadingActive()
	if loadingLine {
		total++
	}
	// scroll counts lines from the bottom. While the user is scrolled up,
	// new output growing the transcript must not pull the viewport down:
	// grow scroll by the same delta so the visible lines stay put. At the
	// bottom (scroll == 0) it keeps following the tail.
	if t.scroll > 0 && t.scrollTotal > 0 && total > t.scrollTotal {
		t.scroll += total - t.scrollTotal
	}
	t.scrollTotal = total
	maxScroll := 0
	if total > transH {
		maxScroll = total - transH
	}
	t.scrollMax = maxScroll
	if t.scroll > maxScroll {
		t.scroll = maxScroll
	}
	if t.scroll < 0 {
		t.scroll = 0
	}
	end := total - t.scroll
	start := end - transH

	screen := make([]sweet.Line, h+1)
	put := func(row int, line sweet.Line) {
		if row < 1 || row > h || len(line) == 0 {
			return
		}
		line = clipLine(line, contentW)
		if left > 0 {
			line = append(sweet.Line{{Text: strings.Repeat(" ", left)}}, line...)
		}
		screen[row] = line
	}

	t.modelHit.row, t.modelHit.x1, t.modelHit.x2 = 0, 0, 0
	t.checklistHit.row, t.checklistHit.x1, t.checklistHit.x2 = 0, 0, 0
	t.subagentStatusHit.row, t.subagentStatusHit.x1, t.subagentStatusHit.x2 = 0, 0, 0
	t.infoHit.row, t.infoHit.x1, t.infoHit.x2 = 0, 0, 0
	t.agentPicker.top, t.agentPicker.bottom = 0, 0
	t.agentPicker.hits = map[int]int{}

	t.pickerModelRows = map[int]int{}
	t.pickerEffortRow = 0
	t.pickerEffortHits = nil
	t.pickerTop, t.pickerBottom = 0, 0
	t.checklistTop, t.checklistBottom = 0, 0
	t.slashHits = map[int]int{}
	t.slashTop, t.slashBottom = 0, 0
	t.subagentHits = map[int]int{}
	t.subagentTop, t.subagentBottom = 0, 0
	t.sessionPickerTopReset()
	if panelH > 0 {
		t.pickerTop, t.pickerBottom = panelTop, panelTop+panelH-1
		if t.checklistOpen {
			t.checklistTop, t.checklistBottom = panelTop, panelTop+panelH-1
		}
		if showingSlash {
			t.slashTop, t.slashBottom = panelTop, panelTop+panelH-1
			for rel, idx := range t.slashHitRel {
				t.slashHits[panelTop+rel] = idx
			}
		}
		if t.subagentOpen {
			t.subagentTop, t.subagentBottom = panelTop, panelTop+panelH-1
			for rel, idx := range t.subagentHitRel {
				t.subagentHits[panelTop+rel] = idx
			}
		}
		if t.sessionPicker.open {
			t.sessionPicker.top, t.sessionPicker.bottom = panelTop, panelTop+panelH-1
			t.sessionPicker.hits = map[int]int{}
			for rel, idx := range t.sessionPicker.hitRel {
				t.sessionPicker.hits[panelTop+rel] = idx
			}
		}
		if t.agentPicker.open {
			t.agentPicker.top, t.agentPicker.bottom = panelTop, panelTop+panelH-1
			t.agentPicker.hits = map[int]int{}
			for rel, idx := range t.agentPicker.hitRel {
				t.agentPicker.hits[panelTop+rel] = idx
			}
		}
		for rel, idx := range t.picker.hitModels {
			t.pickerModelRows[panelTop+rel] = idx
		}
		if t.picker.hitEffort > 0 {
			t.pickerEffortRow = panelTop + t.picker.hitEffort
			hits := make([]effortHit, 0, len(t.picker.hitEffortAt))
			for _, e := range t.picker.hitEffortAt {
				e.X1 += left
				e.X2 += left
				hits = append(hits, e)
			}
			t.pickerEffortHits = hits
		}
		for i, line := range panel {
			put(panelTop+i, line)
		}
	}

	t.frameSeq++
	seq := t.frameSeq
	t.toolRows = map[int]bool{}
	for _, e := range layout {
		entryEnd := e.displayStart + e.h
		if entryEnd <= start || e.start >= end {
			continue
		}
		t.items[e.idx].keepFrame = seq
		if e.hasDivider {
			dividerPos := e.start + contentGapY
			if dividerPos >= start && dividerPos < end {
				put(transTop+(dividerPos-start), conclusionDivider(contentW))
			}
		}
		if e.isTool && e.displayStart >= start && e.displayStart < end {
			row := transTop + (e.displayStart - start)
			if row >= transTop && row <= transBottom {
				t.toolRows[row] = true
			}
		}
		from := 0
		if start > e.displayStart {
			from = start - e.displayStart
		}
		to := e.h
		if end < entryEnd {
			to = end - e.displayStart
		}
		if from >= to {
			continue
		}
		it := &t.items[e.idx]
		rendered := t.itemVisibleLines(it, e.idx, contentW, t.expandTools)
		if to > len(rendered) {
			to = len(rendered)
		}
		for j := from; j < to; j++ {
			pos := e.displayStart + j
			row := transTop + (pos - start)
			if row >= transTop && row <= transBottom {
				put(row, rendered[j])
			}
		}
	}
	if loadingLine {
		pos := total - 1
		if pos >= start && pos < end {
			put(transTop+(pos-start), t.turnLoadingLine())
		}
	}
	t.evictLineCache(seq)

	boxRow := func(spans sweet.Line) sweet.Line {
		used := spansWidth(spans)
		pad := innerW - used
		if pad < 0 {
			pad = 0
		}
		line := sweet.Line{{Text: "│", Style: "2"}, {Text: " "}}
		line = append(line, spans...)
		if pad > 0 {
			line = append(line, sweet.Span{Text: strings.Repeat(" ", pad)})
		}
		line = append(line, sweet.Span{Text: " "}, sweet.Span{Text: "│", Style: "2"})
		return line
	}
	topLine, modelStart, modelW, badgeStart, badgeW, statusStart, statusW := t.composerTopLine(contentW)
	put(boxTop, topLine)
	if modelStart >= 0 && modelW > 0 {
		t.modelHit.row = boxTop
		t.modelHit.x1 = left + modelStart + 1
		t.modelHit.x2 = t.modelHit.x1 + modelW - 1
	}
	if badgeStart >= 0 && badgeW > 0 {
		t.checklistHit.row = boxTop
		t.checklistHit.x1 = left + badgeStart + 1
		t.checklistHit.x2 = t.checklistHit.x1 + badgeW - 1
	}
	if statusStart >= 0 && statusW > 0 && strings.HasPrefix(t.status(), "子代理") {
		t.subagentStatusHit.row = boxTop
		t.subagentStatusHit.x1 = left + statusStart + 1
		t.subagentStatusHit.x2 = t.subagentStatusHit.x1 + statusW - 1
	}
	bottomLine, infoStart, infoW := t.composerBottomLine(contentW)
	put(h, bottomLine)
	if infoStart >= 0 && infoW > 0 {
		t.infoHit.row = h
		t.infoHit.x1 = left + infoStart + 1
		t.infoHit.x2 = t.infoHit.x1 + infoW - 1
	}
	for i, line := range queuedLines {
		put(queueTop+i, boxRow(line))
	}
	for i, label := range attachments {
		spans := sweet.Line{{Text: label, Style: "2"}}
		put(attachTop+i, boxRow(spans))
	}
	t.inputHitTop, t.inputHitBottom = inputTop, inputTop+len(inputLines)-1
	t.inputHitLeft, t.inputHitWidth = left+3, inputW
	selStart, selEnd, hasSel := t.inputSelection()
	ranges := inputLineRanges(t.input, inputW)
	for i, line := range inputLines {
		lineStart := 0
		if inputWinStart+i < len(ranges) {
			lineStart = ranges[inputWinStart+i][0]
		}
		spans := inputLineSpans(line, lineStart, selStart, selEnd, hasSel)
		put(inputTop+i, boxRow(spans))
	}
	if t.selActive {
		start, end := orderedSelection(t.selStart, t.selEnd)
		if start != end {
			for row := start.y; row <= end.y && row <= h; row++ {
				if row < 1 || len(screen[row]) == 0 {
					continue
				}
				from, to := left+1, t.width
				if row == start.y && start.x > from {
					from = start.x
				}
				if row == end.y {
					to = end.x
				}
				screen[row] = highlightSelection(screen[row], from, to)
			}
		}
	}
	t.screen = screen
	curRow, curCol := cursorRowInInput, cursorColInInput
	cursorRow := inputTop + curRow
	cursorCol := left + 3 + curCol
	if cursorRow < 1 {
		cursorRow = 1
	}
	if cursorRow > h {
		cursorRow = h
	}
	if cursorCol < 1 {
		cursorCol = 1
	}
	if cursorCol > w {
		cursorCol = w
	}
	return &frameOutput{width: w, height: h, screen: screen, cursorRow: cursorRow, cursorCol: cursorCol}
}

const turnLoadingInterval = 180 * time.Millisecond

var turnLoadingFrames = []rune("▫▪■▪")

func (t *tui) turnLoadingActive() bool {
	return t.busy && !t.thinkStarted.IsZero()
}

// turnLoadingLine is the left-aligned spinner shown below the newest content
// for the whole turn, from the moment its timer starts until it settles.
func (t *tui) turnLoadingLine() sweet.Line {
	if !t.turnLoadingActive() {
		return nil
	}
	frames := turnLoadingFrames
	i := int(t.clockNow().UnixMilli()/turnLoadingInterval.Milliseconds()) % len(frames)
	if i < 0 {
		i += len(frames)
	}
	return sweet.Line{{Text: string(frames[i]), Style: "36"}}
}

// clipLine keeps a rendered row inside the terminal width. A row that wraps
// moves the cursor to the next line and, at the bottom, scrolls the whole
// screen, shifting the input box up.
func clipLine(line sweet.Line, width int) sweet.Line {
	if width <= 0 || line.Width() <= width {
		return line
	}
	if width == 1 {
		return sweet.Line{{Text: "…", Style: "2"}}
	}
	limit := width - 1
	out := make(sweet.Line, 0, len(line)+1)
	used := 0
	for _, s := range line {
		var b strings.Builder
		for _, r := range s.Text {
			rw := sweet.RuneWidth(r)
			if used+rw > limit {
				if b.Len() > 0 {
					out = append(out, sweet.Span{Text: b.String(), Style: s.Style})
				}
				out = append(out, sweet.Span{Text: "…", Style: "2"})
				return out
			}
			b.WriteRune(r)
			used += rw
		}
		if b.Len() > 0 {
			out = append(out, sweet.Span{Text: b.String(), Style: s.Style})
		}
	}
	return out
}

const (
	contentMaxWidth = 116
	contentPadX     = 2
	// contentGapY is the number of blank rows between neighbouring blocks in
	// the main column: transcript items, the panel above the composer, and
	// the composer itself all share this one gap.
	contentGapY = 1
)

// contentGapLines returns the blank rows that separate two main-column
// blocks.
func contentGapLines() []sweet.Line {
	return make([]sweet.Line, contentGapY)
}

// contentGeometry places the terminal UI in a centered reading column on wide
// terminals and leaves a two-cell margin on narrow ones.
func contentGeometry(width int) (left, contentW int) {
	if width <= 0 {
		return 0, 0
	}
	if width >= contentMaxWidth+2*contentPadX {
		return (width - contentMaxWidth) / 2, contentMaxWidth
	}
	left = contentPadX
	contentW = width - 2*contentPadX
	if contentW < 16 {
		left = 0
		contentW = width
	}
	return left, contentW
}

func trimWorktreeHash(name string) string {
	if len(name) > 9 && name[len(name)-9] == '-' {
		ok := true
		for _, c := range name[len(name)-8:] {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				ok = false
				break
			}
		}
		if ok {
			return name[:len(name)-9]
		}
	}
	return name
}

// locationBreadcrumb is the compact project / folder trail in the top bar.
func locationBreadcrumb(cwd string) string {
	if cwd == "" {
		return ""
	}
	trimmed := strings.TrimRight(cwd, "/")
	base := path.Base(trimmed)
	if base == "" || base == "." {
		base = cwd
	}
	parent := path.Base(path.Dir(trimmed))
	if parent != "" && parent != "." && parent != "/" && parent != "~" && parent != base {
		parent = trimWorktreeHash(parent)
		if parent != "" && parent != "." {
			return parent + " / " + base
		}
	}
	return base
}

func joinLineSides(left, right []sweet.Span, width int) sweet.Line {
	lw, rw := spansWidth(left), spansWidth(right)
	if rw > 0 && lw+rw+2 > width {
		right, rw = nil, 0
	}
	if lw > width {
		left = clipLine(sweet.Line(left), width)
		lw = spansWidth(left)
	}
	line := append(sweet.Line{}, left...)
	if rw > 0 {
		if gap := width - lw - rw; gap > 0 {
			line = append(line, sweet.Span{Text: strings.Repeat(" ", gap)})
		}
		line = append(line, right...)
	}
	return line
}

func (t *tui) topbarLine(contentW int) sweet.Line {
	crumb := locationBreadcrumb(t.cwd)
	left := []sweet.Span{{Text: "sweet", Style: "1"}}
	if crumb != "" {
		left = append(left, sweet.Span{Text: " / ", Style: "2"}, sweet.Span{Text: crumb, Style: "2"})
	}
	var right []sweet.Span
	if t.branch != "" {
		right = append(right, sweet.Span{Text: t.branch, Style: "2"})
	}
	return joinLineSides(left, right, contentW)
}

// footerStatusSpans shimmers every status label in the footer, and keeps the
// elapsed time dim.
func (t *tui) footerStatusSpans(status string) []sweet.Span {
	if status == "" {
		return nil
	}
	main, rest := status, ""
	if i := strings.Index(status, " · "); i >= 0 {
		main, rest = status[:i], status[i+len(" · "):]
	}
	var spans []sweet.Span
	if main != "" {
		spans = append(spans, t.shimmerSpans(main, t.clockNow())...)
	}
	if rest != "" {
		spans = append(spans, sweet.Span{Text: " · " + rest, Style: "2"})
	}
	return spans
}

// composerTopLine draws the composer's top border with the live phase and
// elapsed time on the left, the model on the right, and dashes filling the
// remaining rule. When a task checklist exists its progress badge sits
// centered in the border. It returns the column offsets and widths of the
// model and badge inside the content line so clicks can reach them.
func (t *tui) composerTopLine(contentW int) (line sweet.Line, modelStart, modelW, badgeStart, badgeW, statusStart, statusW int) {
	status := t.status()
	var left []sweet.Span
	if status != "" {
		left = t.footerStatusSpans(status)
	}
	model := t.model
	badgeLabel, badgeStyle, hasBadge := t.checklistBadge()
	badgeLabelW := sweet.DisplayWidth(badgeLabel)
	if hasBadge && contentW >= badgeLabelW+6 {
		labelStart := (contentW - badgeLabelW) / 2
		segStart := labelStart - 1
		// The left side keeps the corner, "─ " + status + " " and at
		// least one dash before the badge's leading space.
		if maxStatus := segStart - 5; spansWidth(left) > 0 && spansWidth(left) > maxStatus {
			if maxStatus < 1 {
				left = nil
			} else {
				left = clipLine(sweet.Line(left), maxStatus)
			}
		}
		if w := spansWidth(left); w > 0 {
			statusStart, statusW = 3, w
		}
		// The right side keeps the model, " ─╮" and at least one dash
		// before the badge's trailing space.
		rightW := contentW - (segStart + badgeLabelW + 2)
		if maxModel := rightW - 5; model != "" {
			if maxModel < 1 {
				model = ""
			} else if sweet.DisplayWidth(model) > maxModel {
				model = truncateDisplay(model, maxModel)
			}
		}
		line = sweet.Line{{Text: "╭", Style: "2"}}
		if spansWidth(left) > 0 {
			line = append(line, sweet.Span{Text: "─ ", Style: "2"})
			line = append(line, left...)
			line = append(line, sweet.Span{Text: " ", Style: "2"})
		}
		if dashes := segStart - spansWidth(line); dashes > 0 {
			line = append(line, sweet.Span{Text: strings.Repeat("─", dashes), Style: "2"})
		}
		line = append(line, sweet.Span{Text: " ", Style: "2"})
		badgeStart = spansWidth(line)
		line = append(line, sweet.Span{Text: badgeLabel, Style: badgeStyle}, sweet.Span{Text: " ", Style: "2"})
		if model != "" {
			rw := sweet.DisplayWidth(model)
			fill := rightW - 4 - rw
			line = append(line, sweet.Span{Text: strings.Repeat("─", fill), Style: "2"})
			line = append(line, sweet.Span{Text: " "})
			modelStart = spansWidth(line)
			line = append(line, sweet.Span{Text: model})
			line = append(line, sweet.Span{Text: " ─", Style: "2"}, sweet.Span{Text: "╮", Style: "2"})
			return clipLine(line, contentW), modelStart, rw, badgeStart, badgeLabelW, statusStart, statusW
		}
		if fill := rightW - 1; fill > 0 {
			line = append(line, sweet.Span{Text: strings.Repeat("─", fill), Style: "2"})
		}
		line = append(line, sweet.Span{Text: "╮", Style: "2"})
		return clipLine(line, contentW), -1, 0, badgeStart, badgeLabelW, statusStart, statusW
	}

	leftW := spansWidth(left)
	if leftW > 0 && leftW > contentW-6 {
		left = clipLine(sweet.Line(left), max(contentW-6, 1))
		leftW = spansWidth(left)
	}
	if leftW > 0 {
		statusStart, statusW = 3, leftW
	}
	leftCost := 0
	if leftW > 0 {
		leftCost = leftW + 3 // "─ " + status + " "
	}
	if model != "" {
		avail := contentW - 6 - leftCost
		if avail < 1 {
			model = ""
		} else if sweet.DisplayWidth(model) > avail {
			model = truncateDisplay(model, avail)
		}
	}
	line = sweet.Line{{Text: "╭", Style: "2"}}
	if leftW > 0 {
		line = append(line, sweet.Span{Text: "─ ", Style: "2"})
		line = append(line, left...)
		line = append(line, sweet.Span{Text: " ", Style: "2"})
	}
	if model != "" {
		rw := sweet.DisplayWidth(model)
		fill := contentW - 5 - leftCost - rw
		if fill < 1 {
			fill = 1
		}
		line = append(line, sweet.Span{Text: strings.Repeat("─", fill), Style: "2"})
		line = append(line, sweet.Span{Text: " "})
		modelStart := spansWidth(line)
		line = append(line, sweet.Span{Text: model})
		line = append(line, sweet.Span{Text: " ─", Style: "2"}, sweet.Span{Text: "╮", Style: "2"})
		return clipLine(line, contentW), modelStart, rw, -1, 0, statusStart, statusW
	}
	fill := contentW - 2 - leftCost
	if fill < 1 {
		fill = 1
	}
	line = append(line, sweet.Span{Text: strings.Repeat("─", fill), Style: "2"}, sweet.Span{Text: "╮", Style: "2"})
	return clipLine(line, contentW), -1, 0, -1, 0, statusStart, statusW
}

const locationMaxWidth = 20

// shortLocation formats the checkout cwd and branch within maxWidth terminal
// cells. It keeps the whole label when it fits, then prefers the last folder
// name (with the branch only when both fit), and truncates as a last resort.
func shortLocation(cwd, branch string, maxWidth int) string {
	if cwd == "" {
		return ""
	}
	full := cwd
	if branch != "" {
		full += " (" + branch + ")"
	}
	if sweet.DisplayWidth(full) <= maxWidth {
		return full
	}
	base := path.Base(strings.TrimRight(cwd, "/"))
	if base == "" || base == "." {
		base = cwd
	}
	if branch != "" {
		if withBranch := base + " (" + branch + ")"; sweet.DisplayWidth(withBranch) <= maxWidth {
			return withBranch
		}
	}
	return truncateDisplay(base, maxWidth)
}

func spansWidth(spans []sweet.Span) int {
	w := 0
	for _, s := range spans {
		w += sweet.DisplayWidth(s.Text)
	}
	return w
}

func formatTokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM 词元", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK 词元", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d 词元", n)
	}
}

// formatCount writes a token count with thousands separators, as Amp does
// on its thinking row (1,234 tokens).
func formatCount(n int) string {
	s := strconv.Itoa(n)
	if n < 1000 {
		return s
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// estimateTokens approximates the token count of hidden thinking when the
// provider does not report one. CJK characters count as about one token,
// other text as about four characters per token.
func estimateTokens(s string) int {
	cjk, other := 0, 0
	for _, r := range s {
		if r >= 0x2E80 {
			cjk++
		} else {
			other++
		}
	}
	n := cjk + (other+3)/4
	if n < 1 && strings.TrimSpace(s) != "" {
		return 1
	}
	return n
}

// wrapInput breaks the input into display lines at innerW cells.
func wrapInput(rs []rune, innerW int) [][]rune {
	if len(rs) == 0 {
		return [][]rune{{}}
	}
	var lines [][]rune
	var cur []rune
	curW := 0
	for _, r := range rs {
		if r == '\n' {
			lines = append(lines, cur)
			cur, curW = nil, 0
			continue
		}
		rw := sweet.RuneWidth(r)
		if curW+rw > innerW && len(cur) > 0 {
			lines = append(lines, cur)
			cur, curW = nil, 0
		}
		cur = append(cur, r)
		curW += rw
	}
	lines = append(lines, cur)
	return lines
}

func inputCursorForInput(rs []rune, innerW, cursor, visible int) (row, col int) {
	if innerW < 1 {
		innerW = 1
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(rs) {
		cursor = len(rs)
	}
	type seg struct{ start, end int }
	segs := make([]seg, 0, len(rs)/innerW+2)
	start, curW, lineLen := 0, 0, 0
	for i, r := range rs {
		if r == '\n' {
			segs = append(segs, seg{start, i})
			start, curW, lineLen = i+1, 0, 0
			continue
		}
		rw := sweet.RuneWidth(r)
		if rw < 0 {
			rw = 0
		}
		if curW+rw > innerW && lineLen > 0 {
			segs = append(segs, seg{start, i})
			start, curW, lineLen = i, 0, 0
		}
		curW += rw
		lineLen++
	}
	segs = append(segs, seg{start, len(rs)})
	total := len(segs)
	cursorRow, cursorCol := total-1, 0
	for i, s := range segs {
		if cursor < s.start {
			break
		}
		if cursor <= s.end {
			if cursor == s.end && i < total-1 && !(s.end < len(rs) && rs[s.end] == '\n') {
				cursorRow, cursorCol = i+1, 0
				break
			}
			w := 0
			for _, r := range rs[s.start:cursor] {
				rw := sweet.RuneWidth(r)
				if rw < 0 {
					rw = 0
				}
				w += rw
			}
			cursorRow, cursorCol = i, w
			break
		}
	}
	offset := 0
	if visible > 0 && total > visible {
		offset = total - visible
	}
	row = cursorRow - offset
	if visible > 0 && row < 0 {
		row, col = 0, 0
		return row, col
	}
	if visible > 0 && row >= visible {
		row = visible - 1
	}
	return row, cursorCol
}

// inputWindow returns the lines visible in the composer (at most maxLines),
// the absolute line offset of that window, and the cursor position within it.
// The window follows the cursor so editing earlier lines remains visible.
func inputWindow(rs []rune, innerW, cursor, maxLines int) (lines [][]rune, start, row, col int) {
	lines = wrapInput(rs, innerW)
	absRow, absCol := inputCursorForInput(rs, innerW, cursor, 0)
	total := len(lines)
	if maxLines > 0 && total > maxLines {
		start = absRow - maxLines + 1
		if start < 0 {
			start = 0
		}
		if start > total-maxLines {
			start = total - maxLines
		}
		lines = lines[start : start+maxLines]
	}
	return lines, start, absRow - start, absCol
}

func inputCursor(lines [][]rune, cursor int) (row, col int) {
	left := cursor
	for i, line := range lines {
		if left < len(line) || i == len(lines)-1 {
			for j := 0; j < left && j < len(line); j++ {
				col += sweet.RuneWidth(line[j])
			}
			return i, col
		}
		left -= len(line)
	}
	return len(lines) - 1, 0
}

// statsLines draws the Ctrl+T session statistics panel above the input
// box: turns and steps, LLM and tool time, average first-token latency and
// output speed, matching dsh's session stats.
func (t *tui) statsLines(w int) []sweet.Line {
	if !t.statsOpen {
		return nil
	}
	inner := w - 2
	if inner < 24 {
		return nil
	}
	usable := inner - 2
	border := func(left, right string) sweet.Line {
		return sweet.Line{{Text: left + strings.Repeat("─", inner) + right, Style: "2"}}
	}
	rowLine := func(spans []sweet.Span) sweet.Line {
		line := sweet.Line{{Text: "│", Style: "2"}, {Text: " "}}
		line = append(line, spans...)
		if pad := usable - spansWidth(spans); pad > 0 {
			line = append(line, sweet.Span{Text: strings.Repeat(" ", pad)})
		}
		line = append(line, sweet.Span{Text: " "}, sweet.Span{Text: "│", Style: "2"})
		return line
	}
	var out []sweet.Line
	out = append(out, border("╭", "╮"))
	title, hint := "会话统计", "Ctrl+T 关闭"
	titleSpans := []sweet.Span{{Text: title, Style: "1"}}
	if gap := usable - sweet.DisplayWidth(title) - sweet.DisplayWidth(hint); gap > 1 {
		titleSpans = append(titleSpans, sweet.Span{Text: strings.Repeat(" ", gap)}, sweet.Span{Text: hint, Style: "2"})
	}
	out = append(out, rowLine(titleSpans))
	out = append(out, border("├", "┤"))
	s := t.stats
	rows := [][2]string{
		{"轮次", fmt.Sprintf("%d 轮 · %d 步", s.turns, s.steps)},
		{"总耗时", formatStatDuration(s.totalTime)},
		{"模型耗时", formatStatDuration(s.llmTime)},
		{"工具耗时", formatStatDuration(s.toolTime)},
		{"环境准备", setupStat(s)},
		{"首字延迟", firstTokenAvg(s)},
		{"输出速度", decodeSpeed(s)},
	}
	for _, row := range rows {
		label, value := row[0], row[1]
		valW := usable - sweet.DisplayWidth(label) - 2
		if valW < 1 {
			valW = 1
		}
		value = fitText(value, valW)
		pad := usable - sweet.DisplayWidth(label) - sweet.DisplayWidth(value)
		if pad < 1 {
			pad = 1
		}
		out = append(out, rowLine([]sweet.Span{
			{Text: label, Style: "2"},
			{Text: strings.Repeat(" ", pad)},
			{Text: value, Style: "1"},
		}))
	}
	out = append(out, border("╰", "╯"))
	return out
}

// pickerLines draws the model chooser panel: the model list, the effort
// row, and the hint line, in a bordered box above the input box.
func (t *tui) pickerLines(w int) []sweet.Line {
	if !t.picker.open {
		return nil
	}
	inner := w - 2
	if inner < 16 {
		return nil
	}
	usable := inner - 2
	p := &t.picker
	p.hitModels = map[int]int{}
	p.hitEffort = 0
	p.hitEffortAt = nil
	border := func(left, right string) sweet.Line {
		return sweet.Line{{Text: left + strings.Repeat("─", inner) + right, Style: "2"}}
	}
	var out []sweet.Line
	out = append(out, border("╭", "╮"))
	addRow := func(spans []sweet.Span) {
		line := sweet.Line{{Text: "│", Style: "2"}, {Text: " "}}
		line = append(line, spans...)
		if pad := usable - spansWidth(spans); pad > 0 {
			line = append(line, sweet.Span{Text: strings.Repeat(" ", pad)})
		}
		line = append(line, sweet.Span{Text: " "}, sweet.Span{Text: "│", Style: "2"})
		out = append(out, line)
	}
	models := t.filteredModels()
	if len(models) == 0 {
		addRow([]sweet.Span{{Text: "没有匹配的模型", Style: "2"}})
	} else {
		const maxRows = 6
		cursor := p.cursor
		if cursor >= len(models) {
			cursor = len(models) - 1
		}
		if cursor < 0 {
			cursor = 0
		}
		start := p.scroll
		if cursor < start {
			start = cursor
		}
		if cursor >= start+maxRows {
			start = cursor - maxRows + 1
		}
		if start > len(models)-maxRows {
			start = len(models) - maxRows
		}
		if start < 0 {
			start = 0
		}
		p.scroll = start
		nameW := usable * 45 / 100
		if nameW < 12 {
			nameW = 12
		}
		descW := usable - nameW - 4
		if descW < 4 {
			descW = 4
		}
		for i := start; i < len(models) && i < start+maxRows; i++ {
			m := models[i]
			marker, nameStyle := "  ", ""
			if i == cursor {
				marker, nameStyle = "▸ ", "1"
			}
			name := m.Name
			if name == "" {
				name = m.ID
			}
			desc := m.Provider
			if m.ContextWindow > 0 {
				desc += " · " + formatContext(m.ContextWindow)
			}
			name = fitText(name, nameW)
			desc = fitText(desc, descW)
			pad := nameW - sweet.DisplayWidth(name) + 2
			if pad < 2 {
				pad = 2
			}
			p.hitModels[len(out)] = i
			addRow([]sweet.Span{
				{Text: marker, Style: "2"},
				{Text: name, Style: nameStyle},
				{Text: strings.Repeat(" ", pad)},
				{Text: desc, Style: "2"},
			})
		}
	}
	if len(p.levels) > 1 {
		out = append(out, border("├", "┤"))
		spans := []sweet.Span{{Text: "思考强度", Style: "1"}}
		var lv []sweet.Span
		var widths []int
		total := 0
		for i, l := range p.levels {
			if i > 0 {
				lv = append(lv, sweet.Span{Text: "  "})
				total += 2
			}
			style := "2"
			if i == p.levelIx {
				style = "1"
			}
			name := levelName(l)
			lv = append(lv, sweet.Span{Text: name, Style: style})
			widths = append(widths, sweet.DisplayWidth(name))
			total += sweet.DisplayWidth(name)
		}
		pad := usable - sweet.DisplayWidth("思考强度") - total
		if pad > 0 {
			spans = append(spans, sweet.Span{Text: strings.Repeat(" ", pad)})
		}
		// The content starts at column 3 (border and a space); record where
		// each level sits for mouse clicks.
		x := 3 + sweet.DisplayWidth("思考强度") + max(pad, 0)
		p.hitEffort = len(out)
		for i := range p.levels {
			p.hitEffortAt = append(p.hitEffortAt, effortHit{X1: x, X2: x + widths[i] - 1, Idx: i})
			x += widths[i] + 2
		}
		spans = append(spans, lv...)
		addRow(spans)
	}
	hint := "↑↓ 模型   ←→ 强度   输入筛选   Tab 选择   Esc 关闭"
	if p.filter != "" {
		hint = "筛选：" + p.filter + "▏"
	}
	addRow([]sweet.Span{{Text: fitText(hint, usable), Style: "2"}})
	out = append(out, border("╰", "╯"))
	return out
}

func formatContext(n int) string {
	switch {
	case n >= 1_000_000:
		v := float64(n) / 1e6
		if v == float64(int(v)) {
			return fmt.Sprintf("%dM", int(v))
		}
		return fmt.Sprintf("%.1fM", v)
	case n >= 1_000:
		return fmt.Sprintf("%dK", n/1_000)
	default:
		return strconv.Itoa(n)
	}
}

func levelName(level string) string {
	switch level {
	case "off":
		return "关闭"
	case "minimal":
		return "极简"
	case "low":
		return "低"
	case "medium":
		return "中"
	case "high":
		return "高"
	case "xhigh":
		return "超高"
	case "max":
		return "最高"
	}
	return level
}

// fitText trims s to width cells, with an ellipsis when it had to cut.
func fitText(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if sweet.DisplayWidth(s) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := sweet.RuneWidth(r)
		if w+rw > width-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String() + "…"
}
