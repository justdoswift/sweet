package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func stripANSI(s string) string { return ansiPattern.ReplaceAllString(s, "") }

func lineText(l sweet.Line) string {
	var b strings.Builder
	for _, s := range l {
		b.WriteString(s.Text)
	}
	return b.String()
}

// boxRows splits drawBox's output into its rows, keyed by the 1-based row
// each cursor move names, with ANSI styling stripped.
func boxRows(out string) map[int]string {
	rows := map[int]string{}
	pos := regexp.MustCompile(`\x1b\[(\d+);1H`).FindAllStringSubmatchIndex(out, -1)
	for i, m := range pos {
		row, _ := strconv.Atoi(out[m[2]:m[3]])
		start := m[1]
		end := len(out)
		if i+1 < len(pos) {
			end = pos[i+1][0]
		}
		rows[row] = strings.TrimRight(stripANSI(out[start:end]), " \x00")
	}
	return rows
}

func TestDrawBoxFitsWidth(t *testing.T) {
	cases := []struct {
		w      int
		cwd    string
		branch string
		busy   bool
	}{
		{40, "~/src/gexi", "main", false},
		{60, "~/src/gexi", "main", true},
		{100, "~/src/gexi", "main", true},
		{100, "/private/var/folders/29/40drlvjn4lg9gttsjzzbthtm0000gn/T/TestTmpSweetTUIShot4232131778/002/project", "main", true},
	}
	for _, c := range cases {
		tui := &tui{
			width: c.w, model: "deepseek v4.1 flash", tokens: 26090000,
			cwd: c.cwd, branch: c.branch, busy: c.busy,
			items: []item{{kind: itemToolGroup, tools: []toolCall{{name: "bash", running: true}}}},
		}
		var buf strings.Builder
		tui.drawBox(&buf, 1, c.w, [][]rune{[]rune("hello")})
		rows := boxRows(buf.String())
		for row, text := range rows {
			if got := sweet.DisplayWidth(text); got > c.w {
				t.Errorf("width %d row %d is %d cells: %q", c.w, row, got, text)
			}
		}
		top, ok := rows[1]
		if !ok {
			t.Fatalf("width %d: no top border row", c.w)
		}
		if !strings.HasPrefix(top, "╭") || !strings.HasSuffix(top, "╮") {
			t.Errorf("width %d: top border %q does not close", c.w, top)
		}
		if got := sweet.DisplayWidth(top); got != c.w {
			t.Errorf("width %d: top border is %d cells: %q", c.w, got, top)
		}
		bottom := rows[3]
		if !strings.HasPrefix(bottom, "╰") || !strings.HasSuffix(bottom, "╯") {
			t.Errorf("width %d: bottom border %q does not close", c.w, bottom)
		}
		if got := sweet.DisplayWidth(bottom); got != c.w {
			t.Errorf("width %d: bottom border is %d cells: %q", c.w, got, bottom)
		}
		mid := rows[2]
		if !strings.HasPrefix(mid, "│") || !strings.HasSuffix(mid, "│") {
			t.Errorf("width %d: input row %q does not close", c.w, mid)
		}
		if got := sweet.DisplayWidth(mid); got != c.w {
			t.Errorf("width %d: input row is %d cells: %q", c.w, got, mid)
		}
	}
}

func TestFormatTokens(t *testing.T) {
	cases := map[int]string{
		0:        "0 tok",
		999:      "999 tok",
		1000:     "1.0K tok",
		12345:    "12.3K tok",
		26090000: "26.09M tok",
	}
	for n, want := range cases {
		if got := formatTokens(n); got != want {
			t.Errorf("formatTokens(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestInputCursorOnWrappedLine(t *testing.T) {
	// Ten CJK characters at inner width 10 take two lines of five.
	lines := wrapInput([]rune("一二三四五六七八九十"), 10)
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2", len(lines))
	}
	row, col := inputCursor(lines, 5)
	if row != 1 || col != 0 {
		t.Errorf("cursor at 5 = (%d, %d), want (1, 0)", row, col)
	}
	row, col = inputCursor(lines, 3)
	if row != 0 || col != 6 {
		t.Errorf("cursor at 3 = (%d, %d), want (0, 6)", row, col)
	}
}

func TestToolGroupRendersSummary(t *testing.T) {
	it := &item{kind: itemToolGroup, tools: []toolCall{
		{name: "codemode", args: `const r = await tools.bash(...)`, toolID: "1"},
		{name: "bash", args: "which openkodo", toolID: "2"},
		{name: "bash", args: "cat missing", toolID: "3", err: true},
		{name: "bash", args: "ls", toolID: "4"},
	}}
	collapsed := it.render(80, false)
	if len(collapsed) != 2 {
		t.Fatalf("collapsed group = %d lines, want 2 (summary + digest): %+v", len(collapsed), collapsed)
	}
	if got := lineText(collapsed[0]); got != "✗ Ran 4 commands (1 failed) ▸" {
		t.Errorf("collapsed summary = %q", got)
	}
	if got := lineText(collapsed[1]); !strings.Contains(got, "codemode:") || !strings.Contains(got, "which openkodo") {
		t.Errorf("collapsed digest = %q, want what ran", got)
	}
	expanded := it.render(80, true)
	if len(expanded) < 5 {
		t.Fatalf("expanded group = %d lines: %+v", len(expanded), expanded)
	}
	if got := lineText(expanded[0]); got != "✗ Ran 4 commands (1 failed) ▾" {
		t.Errorf("expanded summary = %q", got)
	}
	if got := lineText(expanded[1]); got != "  ● codemode const r = await tools.bash(...)" {
		t.Errorf("first tool = %q", got)
	}
}

func TestMouseClickTogglesPinnedTools(t *testing.T) {
	ev, ok := mouseEvent("<0;12;28M")
	if !ok || ev.kind != keyMouse || ev.button != 0 || ev.x != 12 || ev.y != 28 || ev.release {
		t.Fatalf("mouseEvent = %+v, %v", ev, ok)
	}
	if rel, ok := mouseEvent("<0;12;28m"); !ok || !rel.release {
		t.Fatalf("release mouseEvent = %+v, %v", rel, ok)
	}
	if _, ok := mouseEvent("<0;12;28"); ok {
		t.Fatal("a malformed report was accepted")
	}

	tui := &tui{toolRows: map[int]bool{28: true}, width: 100}
	tui.onKey(ev)
	if !tui.expandTools {
		t.Fatal("clicking the summary line did not expand the group")
	}
	// A click elsewhere leaves it alone.
	tui.onKey(keyEvent{kind: keyMouse, button: 0, x: 5, y: 10})
	if !tui.expandTools {
		t.Fatal("a click outside the summary collapsed the group")
	}
	tui.onKey(ev)
	if tui.expandTools {
		t.Fatal("clicking the summary again did not collapse the group")
	}
	// Wheel down scrolls the transcript up and never below zero.
	tui.onKey(keyEvent{kind: keyMouse, button: 65, y: 5})
	if tui.scroll != 0 {
		t.Fatalf("scroll = %d, want 0", tui.scroll)
	}
	tui.onKey(keyEvent{kind: keyMouse, button: 64, y: 5})
	if tui.scroll != 3 {
		t.Fatalf("scroll = %d, want 3", tui.scroll)
	}
}

func TestModelPickerFiltersAndCyclesEffort(t *testing.T) {
	tui := &tui{
		width: 80,
		model: "DeepSeek V4.1 Flash", modelID: "deepseek-v4.1-flash", modelProvider: "openkodo", thinking: "high",
		picker: modelPicker{
			open: true,
			models: []modelInfo{
				{ID: "deepseek-v4.1-flash", Name: "DeepSeek V4.1 Flash", Provider: "openkodo", ContextWindow: 128000},
				{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", Provider: "openai", ContextWindow: 200000},
				{ID: "gemini-4-neon", Name: "Gemini 4 Neon", Provider: "google", ContextWindow: 1000000},
			},
			levels:  []string{"off", "high", "max"},
			levelIx: 1,
		},
	}
	if got := tui.filteredModels(); len(got) != 3 {
		t.Fatalf("unfiltered = %d models", len(got))
	}
	tui.onPickerKey(keyEvent{kind: keyRune, r: 'g'})
	got := tui.filteredModels()
	if len(got) != 2 || got[0].ID != "gpt-6.3-astra" || got[1].ID != "gemini-4-neon" {
		t.Fatalf("filter g = %+v", got)
	}
	tui.onPickerKey(keyEvent{kind: keyBackspace})
	for _, r := range "kodo" {
		tui.onPickerKey(keyEvent{kind: keyRune, r: r})
	}
	got = tui.filteredModels()
	if len(got) != 1 || got[0].Provider != "openkodo" {
		t.Fatalf("filter kodo = %+v", got)
	}
	tui.onPickerKey(keyEvent{kind: keyDown})
	tui.onPickerKey(keyEvent{kind: keyRight})
	if tui.picker.levelIx != 2 {
		t.Fatalf("effort index = %d, want 2", tui.picker.levelIx)
	}
	var texts []string
	for _, l := range tui.pickerLines(80) {
		texts = append(texts, lineText(l))
	}
	panel := strings.Join(texts, "\n")
	for _, want := range []string{"▸ DeepSeek V4.1 Flash", "openkodo · 128K", "Effort", "Max", "search: kodo"} {
		if !strings.Contains(panel, want) {
			t.Errorf("picker is missing %q:\n%s", want, panel)
		}
	}
	for _, l := range tui.pickerLines(80) {
		if w := l.Width(); w > 80 {
			t.Errorf("picker line width %d > 80: %q", w, lineText(l))
		}
	}
	tui.onPickerKey(keyEvent{kind: keyEsc})
	if tui.picker.open {
		t.Fatal("Esc did not close the picker")
	}
}

func TestDrawBoxRecordsModelHit(t *testing.T) {
	tui := &tui{width: 80, model: "GPT-6.3 Astra", tokens: 16600, cwd: "~/src/gexi", branch: "main"}
	var buf strings.Builder
	tui.drawBox(&buf, 5, 80, [][]rune{[]rune("hi")})
	hit := tui.modelHit
	if hit.row != 5 || hit.x2 <= hit.x1 || hit.x2 > 80 {
		t.Fatalf("modelHit = %+v", hit)
	}
	row := boxRows(buf.String())[5]
	if !strings.Contains(row, "GPT-6.3 Astra") {
		t.Fatalf("top border = %q", row)
	}
}

func cellsOf(s string) []string {
	var cells []string
	for _, r := range s {
		cells = append(cells, string(r))
		if sweet.RuneWidth(r) == 2 {
			cells = append(cells, "")
		}
	}
	return cells
}

func cellsAt(s string, x1, x2 int) string {
	cells := cellsOf(s)
	if x1 < 1 {
		x1 = 1
	}
	if x2 > len(cells) {
		x2 = len(cells)
	}
	if x1 > x2 || x1 > len(cells) {
		return ""
	}
	return strings.Join(cells[x1-1:x2], "")
}

func TestModelPickerMouseHits(t *testing.T) {
	tui := &tui{
		width: 90,
		picker: modelPicker{
			open: true,
			models: []modelInfo{
				{ID: "a", Name: "Model A", Provider: "p", ContextWindow: 128000},
				{ID: "b", Name: "Model B", Provider: "p", ContextWindow: 200000},
			},
			levels:  []string{"off", "low", "high", "max"},
			levelIx: 2,
		},
	}
	lines := tui.pickerLines(90)
	if len(tui.picker.hitModels) != 2 {
		t.Fatalf("model hit rows = %v", tui.picker.hitModels)
	}
	for rel, idx := range tui.picker.hitModels {
		if got := lineText(lines[rel]); !strings.Contains(got, tui.picker.models[idx].Name) {
			t.Errorf("hit row %d is %q, want %s", rel, got, tui.picker.models[idx].Name)
		}
	}
	effortLine := lineText(lines[tui.picker.hitEffort])
	if len(tui.picker.hitEffortAt) != 4 {
		t.Fatalf("effort hits = %+v", tui.picker.hitEffortAt)
	}
	for _, h := range tui.picker.hitEffortAt {
		if got, want := cellsAt(effortLine, h.X1, h.X2), levelName(tui.picker.levels[h.Idx]); got != want {
			t.Errorf("effort hit %d at %d..%d is %q, want %q", h.Idx, h.X1, h.X2, got, want)
		}
	}
	// Clicking the Max label selects that level without closing the panel.
	maxHit := tui.picker.hitEffortAt[3]
	tui.pickerTop, tui.pickerBottom = 1, 10
	tui.pickerEffortRow = 5
	tui.pickerEffortHits = tui.picker.hitEffortAt
	tui.onMouse(keyEvent{kind: keyMouse, button: 0, x: maxHit.X1, y: 5})
	if tui.picker.levelIx != 3 {
		t.Fatalf("levelIx = %d after clicking Max", tui.picker.levelIx)
	}
	if !tui.picker.open {
		t.Fatal("clicking effort closed the picker")
	}
}

func TestThinkingShowsOnlyInInputBoxStatus(t *testing.T) {
	base := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	now := base
	tui := &tui{width: 60, streamIdx: -1, thinkIdx: -1, busy: true, thinkStarted: base, now: func() time.Time { return now }}
	tui.onEvent(sweet.Record{Type: "message_start", Message: []byte(`{"role":"assistant"}`)})
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "thinking_start"}})
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "thinking_delta", Delta: "先看 "}})
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "thinking_delta", Delta: "目录结构"}})
	if len(tui.items) != 0 {
		t.Fatalf("thinking leaked into chat history: %+v", tui.items)
	}
	if tui.thinkingTokens <= 0 {
		t.Fatalf("live thinking token estimate = %d", tui.thinkingTokens)
	}
	if got := tui.status(); !strings.HasPrefix(got, "Thinking 0s · ") || !strings.HasSuffix(got, " tokens") {
		t.Fatalf("input status while thinking = %q", got)
	}
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "text_delta", Delta: "答案"}})
	if len(tui.items) != 1 || tui.items[0].kind != itemAssistant {
		t.Fatalf("items after answer = %+v", tui.items)
	}
	// message_end supplies the reported reasoning tokens; thinking stays out
	// of the transcript and the count moves to the input box status.
	tui.onEvent(sweet.Record{Type: "message_end", Message: []byte(`{"role":"assistant","stopReason":"stop","content":[{"type":"thinking","thinking":"最终思考"},{"type":"text","text":"最终答案"}],"usage":{"input":10,"output":50,"cacheRead":0,"cacheWrite":0,"reasoning":1234,"totalTokens":60}}`)})
	if got := tui.thinkingTokens; got != 1234 {
		t.Errorf("thinking tokens = %d, want 1234", got)
	}
	if len(tui.items) != 1 || tui.items[0].kind != itemAssistant {
		t.Fatalf("thinking appeared in chat history: %+v", tui.items)
	}
	if got := tui.items[0].text; got != "最终答案" {
		t.Errorf("answer text = %q", got)
	}
	if got := tui.status(); got != "Thinking 0s · 1,234 tokens" {
		t.Errorf("input status = %q, want Thinking 0s · 1,234 tokens", got)
	}
	if tui.streamIdx != -1 || tui.thinkIdx != -1 {
		t.Errorf("stream indices not reset: %d %d", tui.streamIdx, tui.thinkIdx)
	}
}

func TestThinkingStatusShowsElapsedTime(t *testing.T) {
	base := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	now := base
	tui := &tui{width: 80, busy: true, thinkStarted: base, now: func() time.Time { return now }}
	if got := tui.status(); got != "Thinking 0s" {
		t.Fatalf("status at start = %q", got)
	}
	var buf strings.Builder
	tui.drawBox(&buf, 1, 80, [][]rune{[]rune("hello")})
	if bottom := boxRows(buf.String())[3]; !strings.Contains(bottom, "~ Thinking 0s") {
		t.Errorf("input box bottom = %q, want Thinking timer", bottom)
	}
	now = base.Add(3 * time.Second)
	if got := tui.status(); got != "Thinking 3s" {
		t.Errorf("status after 3s = %q", got)
	}
	now = base.Add(65 * time.Second)
	if got := tui.status(); got != "Thinking 1m05s" {
		t.Errorf("status after 65s = %q", got)
	}
}

func TestResponseTimerRunsThroughTools(t *testing.T) {
	base := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	now := base
	tui := &tui{width: 80, streamIdx: -1, thinkIdx: -1, busy: true, thinkStarted: base, now: func() time.Time { return now }}
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "bash", ToolCallID: "t1", Args: []byte(`{"command":"ls"}`)})
	if got := tui.status(); got != "Running bash 0s" {
		t.Fatalf("status during tool = %q", got)
	}
	now = base.Add(4 * time.Second)
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "t1"})
	if got := tui.status(); got != "Thinking 4s" {
		t.Errorf("status after tool = %q, want total response timer to continue", got)
	}
	now = base.Add(6 * time.Second)
	if got := tui.status(); got != "Thinking 6s" {
		t.Errorf("status 6s after start = %q", got)
	}
	tui.onEvent(sweet.Record{Type: "agent_settled"})
	if got := tui.status(); got != "" {
		t.Errorf("status after settle = %q, want empty", got)
	}
}

func TestTUIStatusNamesToolAndSetupTime(t *testing.T) {
	base := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	now := base
	tui := &tui{width: 80, streamIdx: -1, thinkIdx: -1, busy: true, thinkStarted: base, now: func() time.Time { return now }, toolStarts: map[string]time.Time{}}
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "bash", ToolCallID: "c1", Args: []byte(`{"command":"ls"}`)})
	if got := tui.status(); got != "Running bash 0s" {
		t.Fatalf("status during bash = %q", got)
	}
	now = base.Add(2 * time.Second)
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolName: "bash", ToolCallID: "c1"})
	if got := tui.status(); got != "Thinking 2s" {
		t.Errorf("status after bash = %q", got)
	}
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "codemode", ToolCallID: "c2", Args: []byte(`{"code":"..."}`)})
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "bash", ToolCallID: "c2/1", ParentToolCallID: "c2", Args: []byte(`{"command":"python3 -m pip install foo"}`)})
	if got := tui.status(); got != "Running bash (setup) 2s" {
		t.Fatalf("status during setup = %q", got)
	}
	var box strings.Builder
	tui.drawBox(&box, 1, 80, [][]rune{[]rune("hello")})
	if bottom := boxRows(box.String())[3]; !strings.Contains(bottom, "~ Running bash (setup) 2s") {
		t.Errorf("input box bottom = %q, want setup phase and elapsed time", bottom)
	} else if w := sweet.DisplayWidth(bottom); w > 80 {
		t.Errorf("input box bottom width = %d, want <= 80: %q", w, bottom)
	}
	now = base.Add(5 * time.Second)
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolName: "bash", ToolCallID: "c2/1", ParentToolCallID: "c2", DurationMs: 3000})
	if tui.stats.setupTime != 3*time.Second || tui.stats.setupCalls != 1 {
		t.Fatalf("setup stats = %v/%d, want 3s/1", tui.stats.setupTime, tui.stats.setupCalls)
	}
	now = base.Add(6 * time.Second)
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolName: "codemode", ToolCallID: "c2"})
	tui.onEvent(sweet.Record{Type: "agent_settled"})
	var summary string
	for _, it := range tui.items {
		if it.kind == itemNote {
			summary = it.text
		}
	}
	if !strings.Contains(summary, "setup 3.0s") {
		t.Errorf("turn summary missing setup time: %q", summary)
	}
	tui.statsOpen = true
	var panel strings.Builder
	for _, l := range tui.statsLines(80) {
		panel.WriteString(lineText(l) + "\n")
	}
	for _, want := range []string{"Setup time", "3.0s · 1 calls"} {
		if !strings.Contains(panel.String(), want) {
			t.Errorf("stats panel missing %q in:\n%s", want, panel.String())
		}
	}
}

func TestThinkingTokenCountFallsBackToEstimate(t *testing.T) {
	base := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	tui := &tui{width: 60, streamIdx: -1, thinkIdx: -1, busy: true, thinkStarted: base, now: func() time.Time { return base }}
	tui.onEvent(sweet.Record{Type: "message_end", Message: []byte(`{"role":"assistant","stopReason":"stop","content":[{"type":"thinking","thinking":"Let me think about it."},{"type":"text","text":"ok"}]}`)})
	if len(tui.items) != 1 || tui.items[0].kind != itemAssistant {
		t.Fatalf("items = %+v", tui.items)
	}
	want := estimateTokens("Let me think about it.")
	if want < 1 {
		t.Fatalf("estimateTokens = %d", want)
	}
	if got := tui.thinkingTokens; got != want {
		t.Errorf("thinking tokens = %d, want estimate %d", got, want)
	}
	if got := tui.status(); !strings.HasSuffix(got, " · 6 tokens") {
		t.Errorf("input status = %q, want estimated 6 tokens", got)
	}
}

func TestFormatCount(t *testing.T) {
	cases := map[int]string{0: "0", 999: "999", 1000: "1,000", 1234: "1,234", 1234567: "1,234,567"}
	for n, want := range cases {
		if got := formatCount(n); got != want {
			t.Errorf("formatCount(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestPasteTextStaysInTheInput(t *testing.T) {
	tui := &tui{width: 80}
	tui.onKey(keyEvent{kind: keyPaste, text: "first line\nsecond"})
	if got := string(tui.input); got != "first line\nsecond" {
		t.Fatalf("input = %q", got)
	}
	if tui.cursor != len([]rune("first line\nsecond")) {
		t.Fatalf("cursor = %d", tui.cursor)
	}
	if len(tui.items) != 0 {
		t.Fatalf("paste submitted or added items: %+v", tui.items)
	}
}

func TestPastedImageShowsAsAChipInTheInputBox(t *testing.T) {
	tui := &tui{width: 80}
	tui.attachImage([]byte{0x89, 'P', 'N', 'G'})
	if len(tui.images) != 1 || tui.images[0].Type != "image" || tui.images[0].MimeType != "image/png" {
		t.Fatalf("images = %+v", tui.images)
	}
	if labels := tui.attachmentLabels(80); len(labels) != 1 || labels[0] != "[image 1]" {
		t.Fatalf("labels = %+v", labels)
	}
	var buf strings.Builder
	tui.drawBox(&buf, 1, 80, [][]rune{[]rune("describe this")})
	rows := boxRows(buf.String())
	if !strings.Contains(rows[2], "[image 1]") {
		t.Errorf("attachment row = %q", rows[2])
	}
	if rows[4] == "" || !strings.HasPrefix(rows[4], "╰") || !strings.HasSuffix(rows[4], "╯") {
		t.Errorf("bottom border with attachment = %q", rows[4])
	}
	// Backspace at the start removes the attachment.
	tui.onKey(keyEvent{kind: keyBackspace})
	if len(tui.images) != 0 {
		t.Fatalf("backspace did not remove image: %+v", tui.images)
	}
}

func TestSessionStatsMatchDshAccounting(t *testing.T) {
	base := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	now := base
	tui := &tui{width: 100, streamIdx: -1, thinkIdx: -1, now: func() time.Time { return now }, toolStarts: map[string]time.Time{}}
	tui.busy = true
	tui.thinkStarted = base
	tui.stats.turns = 1
	tui.requestStarted = base
	now = base.Add(time.Second)
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "text_delta", Delta: "Hi"}})
	now = base.Add(5 * time.Second)
	tui.onEvent(sweet.Record{Type: "message_end", Message: []byte(`{"role":"assistant","stopReason":"toolUse","content":[{"type":"text","text":"Hi"}],"usage":{"output":40,"totalTokens":50}}`)})
	if tui.stats.steps != 1 || tui.stats.llmTime != 5*time.Second || tui.stats.ttftTime != time.Second {
		t.Fatalf("after first step = %+v", tui.stats)
	}
	if got := decodeSpeed(tui.stats); got != "10.0 tok/s" {
		t.Errorf("speed after first step = %q", got)
	}
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "bash", ToolCallID: "t1", Args: []byte(`{}`)})
	now = base.Add(8 * time.Second)
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "t1"})
	if tui.stats.toolTime != 3*time.Second {
		t.Fatalf("tool time = %v, want 3s", tui.stats.toolTime)
	}
	now = base.Add(10 * time.Second)
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "text_delta", Delta: "Done"}})
	now = base.Add(14 * time.Second)
	tui.onEvent(sweet.Record{Type: "message_end", Message: []byte(`{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"Done"}],"usage":{"output":60,"totalTokens":70}}`)})
	if tui.stats.steps != 2 || tui.stats.llmTime != 11*time.Second || tui.stats.toolTime != 3*time.Second || tui.stats.ttftSteps != 2 || tui.stats.ttftTime != 3*time.Second {
		t.Fatalf("after second step = %+v", tui.stats)
	}
	if got := decodeSpeed(tui.stats); got != "12.5 tok/s" {
		t.Errorf("speed after second step = %q", got)
	}
	tui.onEvent(sweet.Record{Type: "agent_settled"})
	var summary string
	for _, it := range tui.items {
		if it.kind == itemNote {
			summary = it.text
		}
	}
	if want := "用时 LLM 11.0s · tools 3.0s · first token 1.5s · 12.5 tok/s"; summary != want {
		t.Errorf("turn summary = %q, want %q", summary, want)
	}
	tui.statsOpen = true
	panel := tui.statsLines(80)
	if len(panel) == 0 {
		t.Fatal("no stats panel")
	}
	all := ""
	for _, l := range panel {
		all += lineText(l) + "\n"
	}
	for _, want := range []string{"Session stats", "1 turns · 2 steps", "LLM time", "11.0s", "Tool time", "3.0s", "First token", "1.5s", "Speed", "12.5 tok/s"} {
		if !strings.Contains(all, want) {
			t.Errorf("stats panel missing %q in:\n%s", want, all)
		}
	}
}

func TestPiBesideFindsOnlyExecutables(t *testing.T) {
	dir := t.TempDir()
	if got := piBeside(dir); got != "" {
		t.Fatalf("piBeside on empty dir = %q", got)
	}
	path := filepath.Join(dir, "pi")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := piBeside(dir); got != "" {
		t.Fatalf("piBeside on non-executable = %q", got)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := piBeside(dir); got != path {
		t.Fatalf("piBeside = %q, want %q", got, path)
	}
}

func TestRestoreHistoryShowsOldConversation(t *testing.T) {
	tui := &tui{width: 80}
	raw := []string{
		`{"role":"user","content":"hello"}`,
		`{"role":"assistant","content":[{"type":"thinking","thinking":"secret"},{"type":"text","text":"world"},{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":"ls"}}],"usage":{"input":10,"output":5,"totalTokens":42}}`,
		`{"role":"toolResult","toolCallId":"c1","toolName":"bash","content":[{"type":"text","text":"failed"}],"isError":true}`,
	}
	var msgs []json.RawMessage
	for _, r := range raw {
		msgs = append(msgs, json.RawMessage(r))
	}
	tui.restoreHistory(msgs)
	if len(tui.items) != 3 {
		t.Fatalf("restored items = %+v", tui.items)
	}
	if tui.items[0].kind != itemUser || tui.items[0].text != "hello" {
		t.Errorf("user item = %+v", tui.items[0])
	}
	if tui.items[1].kind != itemAssistant || tui.items[1].text != "world" {
		t.Errorf("assistant item = %+v", tui.items[1])
	}
	if tui.items[2].kind != itemToolGroup || len(tui.items[2].tools) != 1 || !tui.items[2].tools[0].err {
		t.Errorf("tool group = %+v", tui.items[2])
	}
	if tui.tokens != 42 {
		t.Errorf("tokens = %d, want 42", tui.tokens)
	}
}

func TestWithoutGexiEventsEnv(t *testing.T) {
	env := []string{"HOME=/x", "GEXI_PANE=p1", "GEXI_SOCKET=/tmp/s", "TERM=xterm"}
	out := withoutGexiEventsEnv(env)
	want := []string{"HOME=/x", "TERM=xterm"}
	if len(out) != len(want) || out[0] != want[0] || out[1] != want[1] {
		t.Fatalf("env = %v, want %v", out, want)
	}
}

func TestWhitespaceTextDoesNotSplitToolGroups(t *testing.T) {
	tui := &tui{width: 80, streamIdx: -1, thinkIdx: -1, busy: true, toolStarts: map[string]time.Time{}}
	msg := []byte(`{"role":"assistant","stopReason":"toolUse","content":[{"type":"text","text":"\n\n"},{"type":"thinking","thinking":"x"}],"usage":{"totalTokens":1}}`)
	tui.onEvent(sweet.Record{Type: "message_end", Message: msg})
	if len(tui.items) != 0 {
		t.Fatalf("whitespace text became a transcript item: %+v", tui.items)
	}
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "bash", ToolCallID: "t1"})
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "t1"})
	tui.onEvent(sweet.Record{Type: "message_end", Message: msg})
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "bash", ToolCallID: "t2"})
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "t2"})
	if len(tui.items) != 1 || tui.items[0].kind != itemToolGroup || len(tui.items[0].tools) != 2 {
		t.Fatalf("tool groups not merged across whitespace text: %+v", tui.items)
	}
	lines := tui.items[0].render(80, false)
	if len(lines) != 2 || lineText(lines[0]) != "✓ Ran 2 commands ▸" {
		t.Errorf("group summary = %+v", lines)
	}
	if got := lineText(lines[1]); got != "  bash · bash" {
		t.Errorf("group digest = %q", got)
	}
}
