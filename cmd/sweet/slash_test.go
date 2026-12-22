package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/justdoswift/sweet/sweet"
)

func TestSlashMenuFiltersCompletesAndNavigates(t *testing.T) {
	tui := &tui{slashCmds: append(append([]slashCommand(nil), builtinSlashCommands...),
		slashCommand{Name: "review", Description: "Review changes", Source: "prompt"})}
	tui.onKey(keyEvent{kind: keyRune, r: '/'})
	if got := len(tui.slashMatches()); got != len(builtinSlashCommands)+1 {
		t.Fatalf("after / got %d matches, want %d", got, len(builtinSlashCommands)+1)
	}
	if !tui.slashVisible() {
		t.Fatal("slash palette should be visible after /")
	}

	tui.insertText("mo")
	matches := tui.slashMatches()
	if len(matches) != 1 || matches[0].Name != "model" {
		t.Fatalf("query /mo matches = %+v, want only model", matches)
	}

	tui.input = []rune("/")
	tui.cursor = 1
	tui.slashInputChanged()
	tui.onKey(keyEvent{kind: keyDown})
	if tui.slashIndex != 1 {
		t.Fatalf("Down selected %d, want 1", tui.slashIndex)
	}
	tui.onKey(keyEvent{kind: keyUp})
	if tui.slashIndex != 0 {
		t.Fatalf("Up selected %d, want 0", tui.slashIndex)
	}
	if len(tui.slashMatches()) == 0 {
		t.Fatal("expected matches before Tab")
	}
	tui.onKey(keyEvent{kind: keyTab})
	if got := string(tui.input); got != "/model " {
		t.Fatalf("Tab completed input to %q, want %q", got, "/model ")
	}
	if tui.cursor != len(tui.input) {
		t.Fatalf("cursor = %d, want %d", tui.cursor, len(tui.input))
	}
	if tui.slashVisible() {
		t.Fatal("palette should hide once a space begins command arguments")
	}

	tui.input = []rune("/co")
	tui.cursor = len(tui.input)
	tui.slashInputChanged()
	if !tui.slashVisible() {
		t.Fatal("palette should be visible for /co")
	}
	tui.onKey(keyEvent{kind: keyEsc})
	if tui.slashVisible() {
		t.Fatal("Esc should dismiss the palette")
	}
	tui.onKey(keyEvent{kind: keyRune, r: 'm'})
	if !tui.slashVisible() {
		t.Fatal("typing again should reopen the palette")
	}
}

func TestSlashBuiltinsRunLocally(t *testing.T) {
	old := writeClipboard
	defer func() { writeClipboard = old }()
	var copied string
	writeClipboard = func(text string) error {
		copied = text
		return nil
	}

	ui := &tui{responses: make(chan cmdResult, 4), lastAnswer: "hello world"}
	ui.input = []rune("/copy")
	ui.cursor = len(ui.input)
	ui.submit()
	if copied != "hello world" || ui.statusOverride != "已复制" {
		t.Fatalf("copy result: copied=%q status=%q", copied, ui.statusOverride)
	}
	if len(ui.input) != 0 {
		t.Fatalf("input not cleared after /copy: %q", string(ui.input))
	}

	ui.input = []rune("/stats")
	ui.cursor = len(ui.input)
	ui.submit()
	if !ui.statsOpen {
		t.Fatal("/stats should open the stats panel")
	}
	ui.input = []rune("/session")
	ui.cursor = len(ui.input)
	ui.submit()
	if ui.statsOpen {
		t.Fatal("/session should toggle the stats panel closed")
	}

	ui.items = nil
	ui.input = []rune("/hotkeys")
	ui.cursor = len(ui.input)
	ui.submit()
	if len(ui.items) != 1 || ui.items[0].kind != itemNote || !strings.Contains(ui.items[0].text, "Ctrl+P") {
		t.Fatalf("hotkeys note = %+v", ui.items)
	}

	ui.slashCmds = append(append([]slashCommand(nil), builtinSlashCommands...),
		slashCommand{Name: "review", Description: "Review code", Source: "prompt"})
	ui.items = nil
	ui.input = []rune("/help")
	ui.cursor = len(ui.input)
	ui.submit()
	if len(ui.items) != 1 || !strings.Contains(ui.items[0].text, "/model") || !strings.Contains(ui.items[0].text, "/review") {
		t.Fatalf("/help note = %+v", ui.items)
	}

	ui.input = []rune("/quit")
	ui.cursor = len(ui.input)
	ui.submit()
	if !ui.quit {
		t.Fatal("/quit should set quit")
	}

	// An unrecognized slash input is ordinary prompt text, not an error note.
	other := &tui{responses: make(chan cmdResult, 4)}
	other.input = []rune("/zzz")
	other.cursor = len(other.input)
	if other.handleSlashSubmit("/zzz") {
		t.Fatal("unknown slash input should be left for Pi as ordinary prompt text")
	}
	if got := string(other.input); got != "/zzz" {
		t.Fatalf("unknown slash input was changed: %q", got)
	}
	if len(other.items) != 0 {
		t.Fatalf("unknown slash input added items: %+v", other.items)
	}

	// Enter in the palette executes the highlighted builtin directly.
	exec := &tui{responses: make(chan cmdResult, 4)}
	exec.input = []rune("/sta")
	exec.cursor = len(exec.input)
	exec.onKey(keyEvent{kind: keyEnter})
	if !exec.statsOpen {
		t.Fatal("Enter on /stats should run it")
	}
	if len(exec.input) != 0 {
		t.Fatalf("Enter on builtin did not clear input: %q", string(exec.input))
	}
}

func TestSlashDynamicCommandLeftForPi(t *testing.T) {
	tui := &tui{
		responses: make(chan cmdResult, 4),
		slashCmds: append(append([]slashCommand(nil), builtinSlashCommands...),
			slashCommand{Name: "review", Description: "Review code", Source: "prompt"}),
	}
	if tui.handleSlashSubmit("/review these changes") {
		t.Fatal("dynamic prompt command should not be handled locally")
	}
	if got := string(tui.input); got != "" {
		// handleSlashSubmit is called after the caller has read input; it must
		// not mutate or clear it for dynamic commands.
		t.Fatalf("dynamic command unexpectedly mutated input: %q", got)
	}
}

func TestSlashResponsesUpdateState(t *testing.T) {
	old := writeClipboard
	defer func() { writeClipboard = old }()
	var copied string
	writeClipboard = func(text string) error {
		copied = text
		return nil
	}

	tui := &tui{}
	tui.onResponse(cmdResult{kind: "slash:model", resp: sweet.Record{
		Success: true, Data: json.RawMessage(`{"id":"m1","name":"Model One","provider":"prov"}`),
	}})
	if tui.modelID != "m1" || tui.modelProvider != "prov" || tui.model != "Model One" {
		t.Fatalf("model state = %q/%q/%q", tui.model, tui.modelID, tui.modelProvider)
	}
	if len(tui.items) == 0 || !strings.Contains(tui.items[len(tui.items)-1].text, "模型：Model One") {
		t.Fatalf("model note = %+v", tui.items)
	}

	tui.onResponse(cmdResult{kind: "slash:thinking", resp: sweet.Record{
		Success: true, Data: json.RawMessage(`{"level":"high"}`),
	}})
	if tui.thinking != "high" {
		t.Fatalf("thinking = %q, want high", tui.thinking)
	}

	tui.onResponse(cmdResult{kind: "slash:compact", resp: sweet.Record{
		Success: true, Data: json.RawMessage(`{"tokensBefore":1000,"estimatedTokensAfter":250}`),
	}})
	if last := tui.items[len(tui.items)-1].text; !strings.Contains(last, "1000") || !strings.Contains(last, "250") {
		t.Fatalf("compact note = %q", last)
	}

	tui.lastAnswer = ""
	tui.onResponse(cmdResult{kind: "slash:copy", resp: sweet.Record{
		Success: true, Data: json.RawMessage(`{"text":"copied text"}`),
	}})
	if copied != "copied text" || tui.statusOverride != "已复制" {
		t.Fatalf("copy response copied=%q status=%q", copied, tui.statusOverride)
	}

	tui.onResponse(cmdResult{kind: "slash:name", resp: sweet.Record{Success: true}, payload: "My Session"})
	if last := tui.items[len(tui.items)-1].text; !strings.Contains(last, "My Session") {
		t.Fatalf("name note = %q", last)
	}
	tui.onResponse(cmdResult{kind: "slash:export", resp: sweet.Record{
		Success: true, Data: json.RawMessage(`{"path":"/tmp/session.html"}`),
	}})
	if last := tui.items[len(tui.items)-1].text; !strings.Contains(last, "/tmp/session.html") {
		t.Fatalf("export note = %q", last)
	}
	tui.onResponse(cmdResult{kind: "slash:new", resp: sweet.Record{
		Success: true, Data: json.RawMessage(`{"cancelled":true}`),
	}})
	if last := tui.items[len(tui.items)-1].text; !strings.Contains(last, "已取消新建会话") {
		t.Fatalf("new cancelled note = %q", last)
	}
	tui.onResponse(cmdResult{kind: "slash:model", resp: sweet.Record{Success: false, Error: "boom"}})
	if last := tui.items[len(tui.items)-1].text; !strings.Contains(last, "boom") {
		t.Fatalf("error note = %q", last)
	}
}

func TestSlashSourceLabelsUseChinese(t *testing.T) {
	for source, want := range map[string]string{"prompt": "提示词", "extension": "扩展", "skill": "技能", "builtin": "内置"} {
		if got := slashSourceLabel(source); got != want {
			t.Errorf("slashSourceLabel(%q) = %q, want %q", source, got, want)
		}
	}
}

func TestSlashPanelRendersAndMouseClickRunsCommand(t *testing.T) {
	ui := &tui{width: 80, height: 30, model: "pi", input: []rune("/"), cursor: 1}
	out := ui.frame()
	plain := stripANSI(out)
	for _, want := range []string{"命令", "/model", "/compact", "/tree", "/fork", "/autocompact", "Tab 补全"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("slash panel missing %q in frame:\n%s", want, plain)
		}
	}
	if ui.slashTop == 0 || ui.slashBottom == 0 {
		t.Fatal("slash panel hit bounds were not recorded")
	}

	ui.input = []rune("/stats")
	ui.cursor = len(ui.input)
	ui.slashInputChanged()
	ui.frame()
	matches := ui.slashMatches()
	statsIdx := -1
	for i, c := range matches {
		if c.Name == "stats" {
			statsIdx = i
			break
		}
	}
	if statsIdx < 0 {
		t.Fatal("/stats not found in slash matches")
	}
	row := 0
	for r, idx := range ui.slashHits {
		if idx == statsIdx {
			row = r
			break
		}
	}
	if row == 0 {
		t.Fatalf("/stats row missing in slash hits: %+v", ui.slashHits)
	}

	ui.clickAt(cellPos{x: 10, y: row})
	if !ui.statsOpen {
		t.Fatalf("clicking /stats row %d did not toggle stats; hits=%+v", row, ui.slashHits)
	}
	if ui.selecting {
		t.Fatal("clicks on the slash palette should not start a drag selection")
	}

	for _, width := range []int{32, 40, 60} {
		narrow := &tui{width: width, height: 20, model: "pi", input: []rune("/"), cursor: 1}
		rows := frameSegments(narrow.frame())
		for row, segs := range rows {
			if got := sweet.DisplayWidth(strings.Join(segs, "")); got > width {
				t.Fatalf("width %d row %d is %d cells", width, row, got)
			}
		}
		if narrow.slashTop == 0 {
			t.Fatalf("width %d: slash panel not rendered", width)
		}
	}
}
