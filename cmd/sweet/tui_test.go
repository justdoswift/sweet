package main

import (
	"encoding/json"
	"fmt"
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

func TestFrameFitsWidthAcrossTerminalSizes(t *testing.T) {
	cases := []struct {
		w      int
		cwd    string
		branch string
	}{
		{40, "~/src/gexi", "main"},
		{60, "~/src/gexi", "main"},
		{100, "~/src/gexi", "main"},
		{140, "/private/var/folders/29/40drlvjn4lg9gttsjzzbthtm0000gn/T/TestTmpSweetTUIShot4232131778/002/project", "feature/long-branch-name"},
	}
	for _, c := range cases {
		tui := &tui{
			width: c.w, height: 20, model: "deepseek v4.1 flash", tokens: 26090000,
			cwd: c.cwd, branch: c.branch, busy: true,
			input: []rune("hello"),
			items: []item{{kind: itemToolGroup, tools: []toolCall{{name: "bash", running: true, ops: []toolOp{{name: "bash"}}}}}},
		}
		rows := frameSegments(tui.frame())
		for row, segs := range rows {
			if row < 1 || row > tui.height {
				t.Errorf("width %d: cursor addressed out-of-range row %d", c.w, row)
			}
			for _, seg := range segs {
				if got := sweet.DisplayWidth(seg); got > c.w {
					t.Errorf("width %d row %d is %d cells: %q", c.w, row, got, seg)
				}
			}
		}
		inputRow := strings.Join(rows[tui.height-1], "")
		if !strings.Contains(inputRow, "│") || !strings.Contains(inputRow, "│ hello") || strings.Contains(inputRow, "›") {
			t.Errorf("width %d: input row = %q", c.w, inputRow)
		}
		if bottom := strings.Join(rows[tui.height], ""); !strings.Contains(bottom, "╰") || !strings.Contains(bottom, "╯") {
			t.Errorf("width %d: input bottom border = %q", c.w, bottom)
		}
		topBorder := strings.Join(rows[tui.height-2], "")
		if !strings.Contains(topBorder, "╭") || !strings.Contains(topBorder, "╮") || !strings.Contains(topBorder, "正在运行 bash") {
			t.Errorf("width %d: composer top border = %q", c.w, topBorder)
		}
	}
}

// TestFrameHasNoHeaderAndFramedComposer checks the current TUI layout: the
// top header is gone, the composer is enclosed in a border, and the send hint
// is no longer drawn on its right.
func TestFrameHasNoHeaderAndFramedComposer(t *testing.T) {
	tui := &tui{width: 80, height: 20, model: "DeepSeek V4.1 Flash", tokens: 1234, cwd: "~/src/gexi", branch: "main", input: []rune("hello"), cursor: 5}
	frame := tui.frame()
	rows := frameSegments(frame)
	if head := strings.Join(rows[1], ""); strings.Contains(head, "sweet / ") || strings.Contains(head, "gexi") {
		t.Errorf("header should be gone from the first row: %q", head)
	}
	topBorder := strings.Join(rows[tui.height-2], "")
	if !strings.Contains(topBorder, "╭") || !strings.Contains(topBorder, "╮") || !strings.Contains(topBorder, "DeepSeek V4.1 Flash") {
		t.Errorf("composer top border = %q, want framed model", topBorder)
	}
	inputRow := strings.Join(rows[tui.height-1], "")
	if !strings.Contains(inputRow, "│") || !strings.Contains(inputRow, "│ hello") || strings.Contains(inputRow, "›") || !strings.HasSuffix(inputRow, "│") {
		t.Errorf("input row = %q", inputRow)
	}
	bottom := strings.Join(rows[tui.height], "")
	if !strings.Contains(bottom, "╰") || !strings.Contains(bottom, "╯") {
		t.Errorf("input bottom border = %q", bottom)
	}
	plain := stripANSI(frame)
	if strings.Contains(plain, "send") || strings.Contains(plain, "⏎") {
		t.Errorf("send hint should be removed from the frame: %q", plain)
	}
	for _, unwanted := range []string{"~/src/gexi", "1,234", "tok"} {
		if strings.Contains(topBorder, unwanted) {
			t.Errorf("composer top border should not show %q: %q", unwanted, topBorder)
		}
	}
}

// TestComposerTopOmitsLocationAndTokens: the composer top border keeps only
// the status and model; the working folder and token count are not drawn there.
func TestComposerTopOmitsLocationAndTokens(t *testing.T) {
	tui := &tui{
		width: 80, height: 20, model: "deepseek v4.1 flash", tokens: 26090000,
		cwd:    "/Users/gepeng/Library/Application Support/Gexi/worktrees/novelmaker-7203afad/omnislash",
		branch: "omnislash", busy: true,
		input: []rune("hello"),
		items: []item{{kind: itemToolGroup, tools: []toolCall{{name: "bash", running: true, ops: []toolOp{{name: "bash"}}}}}},
	}
	topBorder := strings.Join(frameSegments(tui.frame())[tui.height-2], "")
	if got := sweet.DisplayWidth(topBorder); got > 80 {
		t.Errorf("composer top border width = %d, want <= 80: %q", got, topBorder)
	}
	if !strings.Contains(topBorder, "正在运行") || !strings.Contains(topBorder, "bash") {
		t.Errorf("composer top border lost the status: %q", topBorder)
	}
	if !strings.Contains(topBorder, "deepseek v4.1 flash") {
		t.Errorf("composer top border lost the model: %q", topBorder)
	}
	for _, unwanted := range []string{"omnislash", "Library/Application Support", "26.09M", "tok"} {
		if strings.Contains(topBorder, unwanted) {
			t.Errorf("composer top border should not show %q: %q", unwanted, topBorder)
		}
	}
}

func TestShortLocationFitsTwentyCells(t *testing.T) {
	cases := []struct {
		cwd, branch string
		want        string
	}{
		{"~/src/gexi", "main", "~/src/gexi (main)"},
		{"/very/long/path/to/gexi", "main", "gexi (main)"},
		{"/Users/gepeng/Library/Application Support/Gexi/worktrees/novelmaker-7203afad/omnislash", "omnislash", "omnislash"},
		{"/a/b/" + strings.Repeat("x", 30), "main", strings.Repeat("x", 19) + "…"},
		{"/a/b/" + strings.Repeat("中", 12), "", strings.Repeat("中", 9) + "…"},
		{"/", "main", "/ (main)"},
		{"~", "", "~"},
	}
	for _, c := range cases {
		got := shortLocation(c.cwd, c.branch, locationMaxWidth)
		if got != c.want {
			t.Errorf("shortLocation(%q, %q) = %q, want %q", c.cwd, c.branch, got, c.want)
		}
		if sweet.DisplayWidth(got) > locationMaxWidth {
			t.Errorf("shortLocation(%q, %q) width = %d, want <= %d", c.cwd, c.branch, sweet.DisplayWidth(got), locationMaxWidth)
		}
	}
}

func TestRestoreHistoryMergesGroupsAndSummarizesLikeAmp(t *testing.T) {
	mk := func(calls ...[2]string) json.RawMessage {
		var blocks []map[string]any
		for i, call := range calls {
			args, _ := json.Marshal(map[string]string{"code": call[1]})
			blocks = append(blocks, map[string]any{
				"type": "toolCall", "id": fmt.Sprintf("c%d", i), "name": call[0], "arguments": json.RawMessage(args),
			})
		}
		b, _ := json.Marshal(map[string]any{"role": "assistant", "content": blocks})
		return b
	}
	msgs := []json.RawMessage{
		mk([2]string{"codemode", `const r = await tools.bash({command:"go test ./..."}); text(r.output);`}),
		mk([2]string{"codemode", "const img = await tools.read({path:\"/tmp/shot.png\"}); image(img);"}),
		mk([2]string{"codemode", "const f = await tools.read({path:\"a.go\"}); text(f);"}),
		mk([2]string{"codemode", "const code = `line1\nline2\n`;\nconst w = await tools.write({path:\"new.go\", content:code});"}),
		mk([2]string{"codemode", "const path=\"view.go\";\nconst oldText = `a\nb\nc`;\nconst newText = `a\nB\nc\nd`;\nconst e = await tools.edit({path, edits:[{oldText,newText}]});"}),
		mk([2]string{"codemode", `const s = await tools.grep({pattern:"foo"});`}),
		mk([2]string{"codemode", `const f = await tools.fetch({});`}),
	}
	tui := &tui{width: 120}
	tui.restoreHistory(msgs)
	if len(tui.items) != 1 || tui.items[0].kind != itemToolGroup || len(tui.items[0].tools) != 7 {
		t.Fatalf("restored items = %+v, want one merged group of 7 calls", tui.items)
	}
	lines := tui.items[0].render(120, false)
	if len(lines) != 1 {
		t.Fatalf("collapsed history group = %d lines, want 1: %+v", len(lines), lines)
	}
	want := "✓ 运行了 1 个命令，查看了 1 个文件、1 个媒体文件，搜索了 1 次，修改了 2 个文件（+4 -1），调用了 1 个工具 ▸"
	if got := lineText(lines[0]); got != want {
		t.Errorf("history summary = %q, want %q", got, want)
	}
}

func TestStatusShowsStreamingWhileAnswerStreams(t *testing.T) {
	base := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	now := base
	tui := &tui{width: 80, streamIdx: -1, thinkIdx: -1, busy: true, thinkStarted: base, now: func() time.Time { return now }, toolStarts: map[string]time.Time{}}
	now = base.Add(3 * time.Second)
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "text_delta", Delta: "Hello"}})
	if got := tui.status(); got != "生成中 · 3秒" {
		t.Fatalf("status while streaming = %q, want 生成中 · 3s", got)
	}
	now = base.Add(4 * time.Second)
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "thinking_delta", Delta: "hm"}})
	if got := tui.status(); !strings.HasPrefix(got, "思考中 · 4秒") {
		t.Errorf("status while thinking = %q", got)
	}
	now = base.Add(5 * time.Second)
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "bash", ToolCallID: "t1", Args: json.RawMessage(`{"command":"ls"}`)})
	if got := tui.status(); got != "正在运行 bash · 5秒" {
		t.Errorf("status while running tool = %q", got)
	}
	now = base.Add(6 * time.Second)
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "t1"})
	if got := tui.status(); !strings.HasPrefix(got, "思考中 · 6秒") {
		t.Errorf("status after tool = %q", got)
	}
}

func TestClipLineKeepsRowsInsideWidth(t *testing.T) {
	line := sweet.Line{{Text: "abcdef", Style: ""}, {Text: "中文中文", Style: "1"}}
	for _, w := range []int{3, 5, 8, 10} {
		got := clipLine(line, w)
		if width := got.Width(); width > w {
			t.Errorf("clipLine width %d: got %d cells: %q", w, width, lineText(got))
		}
		if !strings.Contains(lineText(got), "…") {
			t.Errorf("clipLine width %d: missing ellipsis: %q", w, lineText(got))
		}
	}
	if got := clipLine(sweet.Line{{Text: "short"}}, 10); got.Width() != 5 || strings.Contains(lineText(got), "…") {
		t.Errorf("short line changed: %q", lineText(got))
	}
}

var cursorMovePattern = regexp.MustCompile(`\x1b\[(\d+);(\d+)H`)

func frameSegments(frame string) map[int][]string {
	matches := cursorMovePattern.FindAllStringSubmatchIndex(frame, -1)
	rows := map[int][]string{}
	for i, m := range matches {
		row, _ := strconv.Atoi(frame[m[2]:m[3]])
		start := m[1]
		end := len(frame)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		rows[row] = append(rows[row], stripANSI(frame[start:end]))
	}
	return rows
}

// TestFrameStaysInsideTerminalWhileScrolling: every cursor-addressed row in
// the frame fits the terminal width, and the input box remains on the bottom
// rows regardless of scroll. A wider row wraps and scrolls the screen,
// floating the input box up.
func TestFrameStaysInsideTerminalWhileScrolling(t *testing.T) {
	longPath := "/Users/gepeng/Library/Application Support/Gexi/worktrees/novelmaker-7203afad/omnislash"
	tools := []toolCall{
		{name: "bash", args: "go test ./...", ops: []toolOp{{name: "bash"}}},
		{name: "read", args: "a.go", ops: []toolOp{{name: "read", path: "a.go"}}},
		{name: "edit", args: "view.go", ops: []toolOp{{name: "edit", path: "view.go", added: 12, removed: 3, diff: true}}},
		{name: "grep", args: "全部", ops: []toolOp{{name: "grep"}}},
		{name: "bash", running: true, args: "sleep", ops: []toolOp{{name: "bash"}}},
	}
	tui := &tui{
		width: 80, height: 20, model: "DeepSeek V4.1 Flash 1214 · OpenKodo", tokens: 26090000,
		cwd: longPath, branch: "omnislash", busy: true, streaming: true,
		input: []rune("请继续检查这个很长的输入内容"), cursor: 15,
		items: []item{
			{kind: itemUser, text: strings.Repeat("请检查这个非常长的用户输入是否会溢出 ", 8)},
			{kind: itemAssistant, text: "## 检查结果\n\n" + strings.Repeat("这是一段很长的说明文字，用来测试换行和宽度限制。", 6)},
			{kind: itemToolGroup, tools: tools},
			{kind: itemNote, text: strings.Repeat("备注信息 ", 30)},
			{kind: itemAssistant, text: strings.Repeat("streaming ", 30)},
		},
	}
	for _, scroll := range []int{0, 3, 12, 40, 12, 0} {
		tui.scroll = scroll
		frame := tui.frame()
		if !strings.HasPrefix(frame, "\x1b[?25l\x1b[?2026h") || !strings.HasSuffix(frame, "\x1b[?25h\x1b[?2026l") {
			t.Fatalf("scroll %d: frame is not a synchronized, cursor-hidden repaint", scroll)
		}
		rows := frameSegments(frame)
		for row, segs := range rows {
			if row < 1 || row > tui.height {
				t.Errorf("scroll %d: cursor addressed out-of-range row %d", scroll, row)
			}
			for _, seg := range segs {
				if got := sweet.DisplayWidth(seg); got > tui.width {
					t.Errorf("scroll %d row %d is %d cells (> %d): %q", scroll, row, got, tui.width, seg)
				}
			}
		}
		if head := strings.Join(rows[1], ""); strings.Contains(head, "sweet / ") {
			t.Errorf("scroll %d: header should be gone: %q", scroll, head)
		}
		topBorder := strings.Join(rows[tui.height-2], "")
		if !strings.Contains(topBorder, "╭") || !strings.Contains(topBorder, "╮") || !strings.Contains(topBorder, "正在运行") || !strings.Contains(topBorder, "bash") {
			t.Errorf("scroll %d: composer top border missing status: %q", scroll, topBorder)
		}
		inputRow := strings.Join(rows[tui.height-1], "")
		if !strings.Contains(inputRow, "│") || strings.Contains(inputRow, "›") || !strings.Contains(inputRow, "│ 请继续检查") {
			t.Errorf("scroll %d: input row missing or moved: %q", scroll, inputRow)
		}
		if bottom := strings.Join(rows[tui.height], ""); !strings.Contains(bottom, "╰") {
			t.Errorf("scroll %d: input bottom border missing: %q", scroll, bottom)
		}
	}
}

func TestFormatTokens(t *testing.T) {
	cases := map[int]string{
		0:        "0 词元",
		999:      "999 词元",
		1000:     "1.0K 词元",
		12345:    "12.3K 词元",
		26090000: "26.09M 词元",
	}
	for n, want := range cases {
		if got := formatTokens(n); got != want {
			t.Errorf("formatTokens(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestUserMessageUsesVerticalBarOnEveryLine(t *testing.T) {
	it := item{kind: itemUser, text: "first line\n" + strings.Repeat("follow-up words ", 8)}
	lines := it.render(60, false)
	if len(lines) < 3 {
		t.Fatalf("rendered %d lines, want multi-line message", len(lines))
	}
	for i, line := range lines {
		text := lineText(line)
		if !strings.HasPrefix(text, "│ ") {
			t.Errorf("line %d = %q, want vertical bar prefix", i, text)
		}
		if strings.Contains(text, "›") {
			t.Errorf("line %d still contains the old prompt marker: %q", i, text)
		}
		if line.Width() > 60 {
			t.Errorf("line %d width = %d, want <= 60", i, line.Width())
		}
	}
	if got := lineText(lines[0]); got != "│ first line" {
		t.Errorf("first line = %q, want vertical bar and text", got)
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
	base := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	it := &item{kind: itemToolGroup, tools: []toolCall{
		{name: "codemode", args: `const r = await tools.bash(...)`, toolID: "1", started: base, ended: base.Add(2 * time.Second)},
		{name: "bash", args: "which openkodo", toolID: "2", started: base, ended: base.Add(2 * time.Second)},
		{name: "bash", args: "cat missing", toolID: "3", err: true, started: base, ended: base.Add(2 * time.Second)},
		{name: "bash", args: "ls", toolID: "4", started: base, ended: base.Add(2 * time.Second)},
	}}
	collapsed := it.render(80, false)
	if len(collapsed) != 1 {
		t.Fatalf("collapsed group = %d lines, want 1 (Amp-style summary): %+v", len(collapsed), collapsed)
	}
	if got := lineText(collapsed[0]); got != "✗ 运行了 4 个命令（1 个失败） ▸" {
		t.Errorf("collapsed summary = %q", got)
	}
	if strings.Contains(lineText(collapsed[0]), "·") {
		t.Errorf("collapsed summary kept a per-group timer: %q", lineText(collapsed[0]))
	}
	expanded := it.render(80, true)
	if len(expanded) < 5 {
		t.Fatalf("expanded group = %d lines: %+v", len(expanded), expanded)
	}
	if got := lineText(expanded[0]); got != "✗ 运行了 4 个命令（1 个失败） ▾" {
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
	click := func(x, y int) {
		tui.onKey(keyEvent{kind: keyMouse, button: 0, x: x, y: y})
		tui.onKey(keyEvent{kind: keyMouse, button: 0, x: x, y: y, release: true})
	}
	click(12, 28)
	if !tui.expandTools {
		t.Fatal("clicking the summary line did not expand the group")
	}
	// A click elsewhere leaves it alone.
	click(5, 10)
	if !tui.expandTools {
		t.Fatal("a click outside the summary collapsed the group")
	}
	click(12, 28)
	if tui.expandTools {
		t.Fatal("clicking the summary again did not collapse it")
	}
	if drag, ok := mouseEvent("<32;12;28M"); !ok || drag.button != 32 || drag.release {
		t.Fatalf("drag mouseEvent = %+v, %v", drag, ok)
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

// TestMouseDragSelectsAndCopiesText: dragging across a painted row selects
// the text, highlights it, and copies it on release without clicking through
// to a tool row or the model picker; the next key clears the selection.
func TestMouseDragSelectsAndCopiesText(t *testing.T) {
	old := writeClipboard
	var copied string
	writeClipboard = func(s string) error { copied = s; return nil }
	defer func() { writeClipboard = old }()

	tui := &tui{width: 80, height: 16, items: []item{{kind: itemAssistant, text: "hello world"}}}
	tui.frame()
	row := 0
	for y := 1; y < len(tui.screen); y++ {
		if strings.Contains(lineText(tui.screen[y]), "hello world") {
			row = y
			break
		}
	}
	if row == 0 {
		t.Fatal("transcript row not found in painted screen")
	}
	line := lineText(tui.screen[row])
	start := strings.Index(line, "hello world")
	x1, x2 := start+1, start+len("hello world")
	tui.onKey(keyEvent{kind: keyMouse, button: 0, x: x1, y: row})
	tui.onKey(keyEvent{kind: keyMouse, button: 32, x: x2, y: row})
	tui.frame()
	foundReverse := false
	for _, sp := range tui.screen[row] {
		if strings.Contains(sp.Text, "hello world") && strings.Contains(";"+sp.Style+";", ";7;") {
			foundReverse = true
		}
	}
	if !foundReverse {
		t.Fatalf("dragged selection is not highlighted: %+v", tui.screen[row])
	}
	if copied != "" {
		t.Fatalf("copied before release: %q", copied)
	}
	tui.onKey(keyEvent{kind: keyMouse, button: 0, x: x2, y: row, release: true})
	if copied != "hello world" {
		t.Fatalf("copied %q, want %q", copied, "hello world")
	}
	if tui.statusOverride != "已复制" || !tui.selActive {
		t.Fatalf("after copy status=%q selActive=%v", tui.statusOverride, tui.selActive)
	}
	tui.onKey(keyEvent{kind: keyRune, r: 'x'})
	if tui.selActive || tui.statusOverride != "" {
		t.Fatalf("typed key did not clear selection: active=%v status=%q", tui.selActive, tui.statusOverride)
	}
}

// TestMouseDragSelectionSpansRows: dragging bottom-right to top-left still
// copies in reading order, with newlines between painted rows.
func TestMouseDragSelectionSpansRows(t *testing.T) {
	old := writeClipboard
	var copied string
	writeClipboard = func(s string) error { copied = s; return nil }
	defer func() { writeClipboard = old }()

	tui := &tui{width: 80, height: 16, items: []item{{kind: itemAssistant, text: "alpha beta  \nsecond line"}}}
	tui.frame()
	row1, row2 := 0, 0
	for y := 1; y < len(tui.screen); y++ {
		text := lineText(tui.screen[y])
		if strings.Contains(text, "alpha beta") {
			row1 = y
		}
		if strings.Contains(text, "second line") {
			row2 = y
		}
	}
	if row1 == 0 || row2 == 0 || row2 <= row1 {
		t.Fatalf("rows not painted as expected: row1=%d row2=%d screen=%v", row1, row2, tui.screen)
	}
	x1 := strings.Index(lineText(tui.screen[row1]), "alpha beta") + 1
	x2 := strings.Index(lineText(tui.screen[row2]), "second line") + len("second line")
	tui.onKey(keyEvent{kind: keyMouse, button: 0, x: x2, y: row2})
	tui.onKey(keyEvent{kind: keyMouse, button: 32, x: x1, y: row1})
	tui.onKey(keyEvent{kind: keyMouse, button: 0, x: x1, y: row1, release: true})
	if want := "alpha beta\nsecond line"; copied != want {
		t.Fatalf("copied %q, want %q", copied, want)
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
	for _, want := range []string{"▸ DeepSeek V4.1 Flash", "openkodo · 128K", "思考强度", "最高", "筛选：kodo"} {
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

func TestFrameRecordsModelHit(t *testing.T) {
	tui := &tui{width: 80, height: 20, model: "GPT-6.3 Astra", tokens: 16600, cwd: "~/src/gexi", branch: "main"}
	rows := frameSegments(tui.frame())
	hit := tui.modelHit
	if hit.row != tui.height-2 || hit.x2 <= hit.x1 || hit.x2 > 80 {
		t.Fatalf("modelHit = %+v", hit)
	}
	row := strings.Join(rows[hit.row], "")
	if !strings.Contains(row, "GPT-6.3 Astra") {
		t.Fatalf("footer row = %q", row)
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

// TestPanelsCloseTheirRightBorder: every picker/stats row is exactly the panel
// width, so the right border lines up with the top and bottom corners.
func TestPanelsCloseTheirRightBorder(t *testing.T) {
	tui := &tui{
		width: 80,
		picker: modelPicker{
			open:   true,
			models: []modelInfo{{ID: "a", Name: "Model A", Provider: "p", ContextWindow: 128000}},
			levels: []string{"off", "high"},
		},
	}
	for _, line := range tui.pickerLines(80) {
		if w := line.Width(); w != 80 {
			t.Errorf("picker line width = %d, want 80: %q", w, lineText(line))
		}
	}
	tui.picker.open = false
	tui.statsOpen = true
	for _, line := range tui.statsLines(80) {
		if w := line.Width(); w != 80 {
			t.Errorf("stats line width = %d, want 80: %q", w, lineText(line))
		}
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
	if got := tui.status(); !strings.HasPrefix(got, "思考中 · 0秒 · ") || !strings.HasSuffix(got, " 词元") {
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
	if got := tui.status(); got != "思考中 · 0秒 · 1,234 词元" {
		t.Errorf("input status = %q, want 思考中 · 0s · 1,234 词元", got)
	}
	if tui.streamIdx != -1 || tui.thinkIdx != -1 {
		t.Errorf("stream indices not reset: %d %d", tui.streamIdx, tui.thinkIdx)
	}
}

func TestThinkingStatusShowsElapsedTime(t *testing.T) {
	base := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	now := base
	tui := &tui{width: 80, busy: true, thinkStarted: base, now: func() time.Time { return now }}
	if got := tui.status(); got != "思考中 · 0秒" {
		t.Fatalf("status at start = %q", got)
	}
	tui.height = 20
	topBorder := strings.Join(frameSegments(tui.frame())[tui.height-2], "")
	if !strings.Contains(topBorder, "思考中 · 0秒") {
		t.Errorf("composer top border = %q, want 思考中 timer", topBorder)
	}
	now = base.Add(3 * time.Second)
	if got := tui.status(); got != "思考中 · 3秒" {
		t.Errorf("status after 3s = %q", got)
	}
	now = base.Add(65 * time.Second)
	if got := tui.status(); got != "思考中 · 1分05秒" {
		t.Errorf("status after 65s = %q", got)
	}
}

func TestResponseTimerRunsThroughTools(t *testing.T) {
	base := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	now := base
	tui := &tui{width: 80, streamIdx: -1, thinkIdx: -1, busy: true, thinkStarted: base, now: func() time.Time { return now }}
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "bash", ToolCallID: "t1", Args: []byte(`{"command":"ls"}`)})
	if got := tui.status(); got != "正在运行 bash · 0秒" {
		t.Fatalf("status during tool = %q", got)
	}
	now = base.Add(4 * time.Second)
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "t1"})
	if got := tui.status(); got != "思考中 · 4秒" {
		t.Errorf("status after tool = %q, want total response timer to continue", got)
	}
	now = base.Add(6 * time.Second)
	if got := tui.status(); got != "思考中 · 6秒" {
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
	if got := tui.status(); got != "正在运行 bash · 0秒" {
		t.Fatalf("status during bash = %q", got)
	}
	now = base.Add(2 * time.Second)
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolName: "bash", ToolCallID: "c1"})
	if got := tui.status(); got != "思考中 · 2秒" {
		t.Errorf("status after bash = %q", got)
	}
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "codemode", ToolCallID: "c2", Args: []byte(`{"code":"..."}`)})
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "bash", ToolCallID: "c2/1", ParentToolCallID: "c2", Args: []byte(`{"command":"python3 -m pip install foo"}`)})
	if got := tui.status(); got != "正在运行 bash（环境准备） · 2秒" {
		t.Fatalf("status during setup = %q", got)
	}
	tui.height = 20
	topBorder := strings.Join(frameSegments(tui.frame())[tui.height-2], "")
	if !strings.Contains(topBorder, "正在运行 bash（环境准备） · 2秒") {
		t.Errorf("composer top border = %q, want setup phase and elapsed time", topBorder)
	} else if w := sweet.DisplayWidth(topBorder); w > 80 {
		t.Errorf("composer top border width = %d, want <= 80: %q", w, topBorder)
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
	if !strings.Contains(summary, "环境准备 3.0秒") {
		t.Errorf("turn summary missing setup time: %q", summary)
	}
	tui.statsOpen = true
	var panel strings.Builder
	for _, l := range tui.statsLines(80) {
		panel.WriteString(lineText(l) + "\n")
	}
	for _, want := range []string{"环境准备", "3.0秒 · 1 次调用"} {
		if !strings.Contains(panel.String(), want) {
			t.Errorf("stats panel missing %q in:\n%s", want, panel.String())
		}
	}
}

// TestThinkingTokenEstimateGrowsSmoothly: streaming deltas carry zeroed
// usage, so the live estimate must grow with each delta instead of staying at
// one token until the provider's final reasoning count arrives. The count must
// also survive the transition to Streaming and a message_end with no thinking
// block, then reset for the next assistant step.
func TestThinkingTokenEstimateGrowsSmoothly(t *testing.T) {
	base := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	tui := &tui{width: 80, streamIdx: -1, thinkIdx: -1, busy: true, thinkStarted: base, now: func() time.Time { return base }}
	tui.onEvent(sweet.Record{Type: "message_start", Message: []byte(`{"role":"assistant"}`)})
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "thinking_start"}})
	last := 0
	for i := 0; i < 12; i++ {
		tui.onEvent(sweet.Record{
			Type:                  "message_update",
			Usage:                 &sweet.Usage{},
			AssistantMessageEvent: &sweet.AssistantEvent{Type: "thinking_delta", Delta: "thinking words "},
		})
		if tui.thinkingTokens < last {
			t.Fatalf("thinking tokens went backwards: %d -> %d", last, tui.thinkingTokens)
		}
		last = tui.thinkingTokens
	}
	if last <= 10 {
		t.Fatalf("thinking estimate stuck at %d after streaming deltas", last)
	}
	if got := tui.status(); !strings.Contains(got, " 词元") {
		t.Fatalf("status while thinking lost tokens: %q", got)
	}
	reasoning := 55
	tui.onEvent(sweet.Record{
		Type:                  "message_update",
		Usage:                 &sweet.Usage{Reasoning: &reasoning},
		AssistantMessageEvent: &sweet.AssistantEvent{Type: "thinking_end", Content: tui.thinkText},
	})
	if tui.thinkingTokens != reasoning {
		t.Fatalf("thinking tokens after thinking_end = %d, want %d", tui.thinkingTokens, reasoning)
	}
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "text_delta", Delta: "answer"}})
	if got := tui.status(); !strings.HasPrefix(got, "生成中 · ") || !strings.Contains(got, "55 词元") {
		t.Errorf("streaming status lost thinking tokens: %q", got)
	}
	tui.onEvent(sweet.Record{Type: "message_end", Message: []byte(`{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"answer"}],"usage":{"reasoning":55}}`)})
	if tui.thinkingTokens != reasoning {
		t.Errorf("thinking tokens after message_end = %d, want %d", tui.thinkingTokens, reasoning)
	}
	tui.onEvent(sweet.Record{Type: "message_start", Message: []byte(`{"role":"assistant"}`)})
	if tui.thinkingTokens != 0 {
		t.Errorf("thinking tokens after next message_start = %d, want 0", tui.thinkingTokens)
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
	if got := tui.status(); !strings.HasSuffix(got, " · 6 词元") {
		t.Errorf("input status = %q, want estimated 6 词元", got)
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
	tui := &tui{width: 80, height: 20}
	tui.attachImage([]byte{0x89, 'P', 'N', 'G'})
	if len(tui.images) != 1 || tui.images[0].Type != "image" || tui.images[0].MimeType != "image/png" {
		t.Fatalf("images = %+v", tui.images)
	}
	if labels := tui.attachmentLabels(80); len(labels) != 1 || labels[0] != "[图片 1]" {
		t.Fatalf("labels = %+v", labels)
	}
	tui.input = []rune("describe this")
	tui.cursor = len(tui.input)
	rows := frameSegments(tui.frame())
	if top := strings.Join(rows[tui.height-3], ""); !strings.Contains(top, "╭") || !strings.Contains(top, "╮") {
		t.Errorf("composer top border = %q", top)
	}
	if input := strings.Join(rows[tui.height-2], ""); !strings.Contains(input, "│ describe this") || strings.Contains(input, "›") || !strings.Contains(input, "│") {
		t.Errorf("input row = %q", input)
	}
	if attach := strings.Join(rows[tui.height-1], ""); !strings.Contains(attach, "[图片 1]") || !strings.Contains(attach, "│") {
		t.Errorf("attachment row = %q", attach)
	}
	if bottom := strings.Join(rows[tui.height], ""); !strings.Contains(bottom, "╰") {
		t.Errorf("input bottom border = %q", bottom)
	}
	// Backspace at the start removes the attachment.
	tui.cursor = 0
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
	if got := decodeSpeed(tui.stats); got != "10.0词元/秒" {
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
	if got := decodeSpeed(tui.stats); got != "12.5词元/秒" {
		t.Errorf("speed after second step = %q", got)
	}
	tui.onEvent(sweet.Record{Type: "agent_settled"})
	var summary string
	for _, it := range tui.items {
		if it.kind == itemNote {
			summary = it.text
		}
	}
	if want := "本轮总耗时：14.0秒 · 模型 11.0秒 · 工具 3.0秒 · 首字延迟 1.5秒 · 输出速度 12.5词元/秒"; summary != want {
		t.Errorf("turn summary = %q, want %q", summary, want)
	}
	if tui.stats.totalTime != 14*time.Second {
		t.Errorf("session total time = %v, want 14s", tui.stats.totalTime)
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
	for _, want := range []string{"会话统计", "1 轮 · 2 步", "总耗时", "14.0秒", "模型耗时", "11.0秒", "工具耗时", "3.0秒", "首字延迟", "1.5秒", "输出速度", "12.5词元/秒"} {
		if !strings.Contains(all, want) {
			t.Errorf("stats panel missing %q in:\n%s", want, all)
		}
	}
}

func TestTurnTotalUsesWallClockNotStageSum(t *testing.T) {
	base := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	now := base.Add(10 * time.Second)
	tui := &tui{width: 100, streamIdx: -1, thinkIdx: -1, now: func() time.Time { return now }, toolStarts: map[string]time.Time{}}
	tui.busy = true
	tui.thinkStarted = base
	tui.stats = sessionStats{turns: 1, steps: 2, llmTime: 4 * time.Second, toolTime: 8 * time.Second}
	tui.onEvent(sweet.Record{Type: "agent_settled"})
	if tui.stats.totalTime != 10*time.Second {
		t.Fatalf("total time = %v, want wall-clock 10s rather than llm+tool 12s", tui.stats.totalTime)
	}
	var summary string
	for _, it := range tui.items {
		if it.kind == itemNote {
			summary = it.text
		}
	}
	if !strings.HasPrefix(summary, "本轮总耗时：10.0秒 · ") {
		t.Fatalf("turn summary = %q, want wall-clock total first", summary)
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

func TestPiBesideNameFindsPiRust(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"pi", "pi-rust"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := piBesideName(dir, "pi-rust"); got != filepath.Join(dir, "pi-rust") {
		t.Fatalf("piBesideName pi-rust = %q, want %q", got, filepath.Join(dir, "pi-rust"))
	}
}

func TestResolvePiVersionEnv(t *testing.T) {
	t.Setenv("SWEET_PI", "")
	t.Setenv("SWEET_PI_VERSION", "pi-rust")
	if got := resolvePi(); got != "pi-rust" {
		t.Fatalf("resolvePi with SWEET_PI_VERSION=pi-rust = %q, want pi-rust", got)
	}
	t.Setenv("SWEET_PI_VERSION", "")
	if got := resolvePi(); got != "pi" {
		t.Fatalf("resolvePi default = %q, want pi", got)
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
	if len(lines) != 1 || lineText(lines[0]) != "✓ 运行了 2 个命令 ▸" {
		t.Errorf("group summary = %+v", lines)
	}
}

func TestThinkingShowsSpinnerUnderTranscript(t *testing.T) {
	base := time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	now := base
	tui := &tui{width: 60, height: 20, streamIdx: -1, thinkIdx: -1, busy: true, thinkStarted: base, now: func() time.Time { return now }}
	tui.items = append(tui.items, item{kind: itemUser, text: "你好"})
	if !tui.spinnerActive() {
		t.Fatal("spinner should be active while thinking")
	}
	rows := frameSegments(tui.frame())
	spinnerRow := 0
	for row := 1; row <= tui.height; row++ {
		if containsAnyRune(strings.Join(rows[row], ""), thinkingSpinnerFrames) {
			spinnerRow = row
			break
		}
	}
	if spinnerRow == 0 {
		t.Fatalf("no spinner frame anywhere in:\\n%s", tui.frame())
	}
	if !strings.Contains(rows[spinnerRow][0], "⠋") {
		t.Fatalf("spinner row = %q, want the first frame at time zero", rows[spinnerRow][0])
	}
	// It sits under the transcript content and above the composer border.
	if content := rows[spinnerRow-2]; !strings.Contains(strings.Join(content, ""), "你好") {
		t.Errorf("content above spinner = %q, want the user line", content)
	}
	if border := rows[spinnerRow+2]; !strings.Contains(strings.Join(border, ""), "╭") {
		t.Errorf("row below the gap = %q, want the composer top border", border)
	}
	// The frame advances with the shared clock instead of freezing.
	first := tui.spinnerLine(now)
	now = base.Add(shimmerFrameInterval)
	second := tui.spinnerLine(now)
	if first[0].Text == second[0].Text {
		t.Fatalf("spinner did not advance: %q then %q", first[0].Text, second[0].Text)
	}
	// Streaming text and running tools have their own progress, so the row goes.
	tui.streaming = true
	if tui.spinnerActive() {
		t.Error("spinner should hide once text streams")
	}
	tui.streaming = false
	tui.items = append(tui.items, item{kind: itemToolGroup, tools: []toolCall{{running: true}}})
	if tui.spinnerActive() {
		t.Error("spinner should hide while a tool runs")
	}
	tui.items = tui.items[:1]
	tui.busy = false
	if tui.spinnerActive() {
		t.Error("spinner should hide when the turn ends")
	}
}

func containsAnyRune(s, set string) bool {
	for _, r := range s {
		if strings.ContainsRune(set, r) {
			return true
		}
	}
	return false
}

