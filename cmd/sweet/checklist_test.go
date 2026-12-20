package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

func checklistEventResult(t *testing.T, todos []checklistItem) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"content": []map[string]any{{"type": "text", "text": "Checklist updated."}},
		"details": map[string]any{"todos": todos},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func allRows(rows map[int]string, height int) string {
	var b strings.Builder
	for i := 1; i <= height; i++ {
		b.WriteString(rows[i])
		b.WriteByte('\n')
	}
	return b.String()
}

func checklistClick(t *tui, x, y int) {
	t.onKey(keyEvent{kind: keyMouse, button: 0, x: x, y: y})
	t.onKey(keyEvent{kind: keyMouse, button: 0, x: x, y: y, release: true})
}

func TestChecklistToolEventUpdatesBadgeAndPopup(t *testing.T) {
	tui := &tui{width: 100, height: 24, model: "test-model"}
	todos := []checklistItem{
		{Text: "Read code", Status: "completed"},
		{Text: "Implement feature", Status: "in_progress"},
		{Text: "Run tests", Status: "pending"},
	}
	args, _ := json.Marshal(map[string]any{"todos": todos})
	result := checklistEventResult(t, todos)

	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolCallID: "c1", ToolName: "checklist", Args: args})
	if len(tui.items) != 0 {
		t.Fatalf("checklist start added transcript items: %+v", tui.items)
	}
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "c1", ToolName: "checklist", Result: result})
	if len(tui.items) != 0 {
		t.Fatalf("checklist end added transcript items: %+v", tui.items)
	}
	if len(tui.checklist) != 3 {
		t.Fatalf("checklist = %+v, want 3 items", tui.checklist)
	}

	rows := boxRows(tui.frame())
	h := tui.height
	badgeRow := h - 2 // the composer's top border
	if got := rows[badgeRow]; !strings.Contains(got, "1/3") || !strings.Contains(got, "╭") || !strings.Contains(got, "╮") {
		t.Fatalf("top border = %q, want the 1/3 badge inside the composer border", got)
	}
	if strings.Contains(allRows(rows, h-3), "1/3") {
		t.Fatalf("badge still occupies its own row above the composer:\n%s", allRows(rows, h))
	}
	if got := rows[h]; strings.Contains(got, "1/3") || !strings.HasSuffix(got, "─╯") {
		t.Fatalf("composer bottom border = %q, want a plain border without the badge", got)
	}
	left, contentW := contentGeometry(tui.width)
	wantPad := (contentW - sweet.DisplayWidth("1/3")) / 2
	wantX1 := left + wantPad + 1
	hit := tui.checklistHit
	if hit.row != badgeRow || hit.x1 != wantX1 || hit.x2 != wantX1+2 {
		t.Fatalf("checklistHit = %+v, want a centered 1/3 hit box at columns %d..%d on row %d", hit, wantX1, wantX1+2, badgeRow)
	}
	if got := cellsAt(rows[badgeRow], hit.x1, hit.x2); got != "1/3" {
		t.Fatalf("hit cells = %q, want 1/3", got)
	}
	if !strings.Contains(rows[badgeRow], "test-model") {
		t.Fatalf("top border lost the model while showing the badge: %q", rows[badgeRow])
	}

	// Clicking the badge opens the popup above the composer with the full list.
	checklistClick(tui, hit.x1, hit.row)
	if !tui.checklistOpen {
		t.Fatal("clicking the checklist badge did not open the popup")
	}
	rows = boxRows(tui.frame())
	popup := allRows(rows, tui.height)
	for _, want := range []string{"任务清单", "1/3", "Read code", "Implement feature", "Run tests", "✓", "▸", "○"} {
		if !strings.Contains(popup, want) {
			t.Errorf("checklist popup missing %q:\n%s", want, popup)
		}
	}
	if tui.checklistTop < 1 || tui.checklistBottom != badgeRow-1-contentGapY {
		t.Fatalf("popup bounds = %d..%d, want a %d-row gap above badge row %d", tui.checklistTop, tui.checklistBottom, contentGapY, badgeRow)
	}
	if gap := strings.TrimSpace(lineText(tui.screen[badgeRow-1])); gap != "" {
		t.Fatalf("row above composer = %q, want the uniform blank gap", gap)
	}
	for i, line := range tui.checklistLines(80, 20) {
		if w := line.Width(); w != 80 {
			t.Errorf("checklist line %d width = %d, want 80: %q", i, w, lineText(line))
		}
	}

	// Typing while the popup is open must not leak into the input.
	tui.onKey(keyEvent{kind: keyRune, r: 'x'})
	if len(tui.input) != 0 || !tui.checklistOpen {
		t.Fatalf("typing while popup open: input=%q open=%v", string(tui.input), tui.checklistOpen)
	}
	// A click inside the popup keeps it open; a click outside closes it.
	checklistClick(tui, 10, tui.checklistTop+1)
	if !tui.checklistOpen {
		t.Fatal("clicking inside the popup closed it")
	}
	checklistClick(tui, 5, 1)
	if tui.checklistOpen {
		t.Fatal("clicking outside the popup did not close it")
	}

	// Reopen and dismiss with Escape and Enter.
	hits := tui.checklistHit
	checklistClick(tui, hits.x1, hits.row)
	if !tui.checklistOpen {
		t.Fatal("second badge click did not reopen the popup")
	}
	tui.onKey(keyEvent{kind: keyEsc})
	if tui.checklistOpen {
		t.Fatal("Escape did not close the checklist popup")
	}
	checklistClick(tui, hits.x1, hits.row)
	if !tui.checklistOpen {
		t.Fatal("third badge click did not reopen the popup")
	}
	tui.onKey(keyEvent{kind: keyEnter})
	if tui.checklistOpen {
		t.Fatal("Enter did not close the checklist popup")
	}

	// A live update while open replaces the list and keeps the popup open.
	checklistClick(tui, hits.x1, hits.row)
	allDone := []checklistItem{
		{Text: "Read code", Status: "completed"},
		{Text: "Implement feature", Status: "completed"},
		{Text: "Run tests", Status: "completed"},
	}
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolName: "checklist", Result: checklistEventResult(t, allDone)})
	rows = boxRows(tui.frame())
	if !strings.Contains(rows[badgeRow], "3/3") {
		t.Fatalf("top border after completion = %q, want 3/3", rows[badgeRow])
	}
	popup = allRows(rows, h)
	if !strings.Contains(popup, "3/3") || strings.Count(popup, "✓") < 3 {
		t.Fatalf("completed popup missing checks:\n%s", popup)
	}
	if !tui.checklistOpen {
		t.Fatal("a non-empty checklist update closed the open popup")
	}

	// A failed tool result must not wipe the visible checklist.
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolName: "checklist", IsError: true, Result: json.RawMessage(`{"details":{"todos":[]}}`)})
	if len(tui.checklist) != 3 || !tui.checklistOpen {
		t.Fatalf("failed result changed checklist: %d items, open=%v", len(tui.checklist), tui.checklistOpen)
	}

	// An empty successful snapshot clears both the list and the badge.
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolName: "checklist", Result: json.RawMessage(`{"details":{"todos":[]}}`)})
	if len(tui.checklist) != 0 || tui.checklistOpen {
		t.Fatalf("cleared checklist = %+v, open=%v", tui.checklist, tui.checklistOpen)
	}
	rows = boxRows(tui.frame())
	if strings.Contains(rows[badgeRow], "3/3") || strings.Contains(rows[badgeRow], "1/3") || tui.checklistHit.row != 0 {
		t.Fatalf("cleared badge still visible: row=%q hit=%+v", rows[badgeRow], tui.checklistHit)
	}
}

func TestChecklistPopupScrollsLongList(t *testing.T) {
	var todos []checklistItem
	for i := 1; i <= 10; i++ {
		todos = append(todos, checklistItem{Text: "Item " + string(rune('0'+i/10)) + string(rune('0'+i%10)), Status: "pending"})
	}
	todos[0].Status = "completed"
	tui := &tui{width: 80, height: 14, model: "m", checklist: todos}
	tui.toggleChecklist()
	if !tui.checklistOpen {
		t.Fatal("toggleChecklist did not open")
	}
	rows := boxRows(tui.frame())
	text := allRows(rows, tui.height)
	if !strings.Contains(text, "1-6 / 共 10") || !strings.Contains(text, "Item 01") || strings.Contains(text, "Item 07") {
		t.Fatalf("first popup window wrong:\n%s", text)
	}
	tui.onKey(keyEvent{kind: keyDown})
	rows = boxRows(tui.frame())
	text = allRows(rows, tui.height)
	if tui.checklistScroll != 1 || !strings.Contains(text, "2-7 / 共 10") || strings.Contains(text, "Item 01") || !strings.Contains(text, "Item 07") {
		t.Fatalf("scroll down wrong (scroll=%d):\n%s", tui.checklistScroll, text)
	}
	tui.onKey(keyEvent{kind: keyPgDn})
	rows = boxRows(tui.frame())
	text = allRows(rows, tui.height)
	if tui.checklistScroll != 4 || !strings.Contains(text, "5-10 / 共 10") || strings.Contains(text, "Item 04") || !strings.Contains(text, "Item 10") {
		t.Fatalf("page down wrong (scroll=%d):\n%s", tui.checklistScroll, text)
	}
	tui.onKey(keyEvent{kind: keyDown})
	if tui.checklistScroll != 4 {
		t.Fatalf("scroll went past the end: %d", tui.checklistScroll)
	}
	// Wheel up moves toward the top of the list.
	tui.onMouse(keyEvent{kind: keyMouse, button: 64})
	if tui.checklistScroll != 3 {
		t.Fatalf("wheel up scroll = %d, want 3", tui.checklistScroll)
	}
	tui.onKey(keyEvent{kind: keyUp})
	if tui.checklistScroll != 2 {
		t.Fatalf("arrow up scroll = %d, want 2", tui.checklistScroll)
	}
}

func TestChecklistRestoresFromHistory(t *testing.T) {
	args := json.RawMessage(`{"todos":[{"text":"Design","status":"completed"},{"text":"Build","status":"in_progress"},{"text":"Verify","status":"pending"}]}`)
	assistant, _ := json.Marshal(map[string]any{
		"role": "assistant",
		"content": []map[string]any{{
			"type": "toolCall", "id": "call-1", "name": "checklist", "arguments": args,
		}},
	})
	toolResult, _ := json.Marshal(map[string]any{
		"role":       "toolResult",
		"toolCallId": "call-1",
		"toolName":   "checklist",
		"content":    []map[string]any{{"type": "text", "text": "Checklist 1/3 completed."}},
		"details": map[string]any{"todos": []map[string]any{
			{"text": "Design", "status": "completed"},
			{"text": "Build", "status": "in_progress"},
			{"text": "Verify", "status": "pending"},
		}},
		"isError": false,
	})
	tui := &tui{width: 100, height: 24, model: "m"}
	tui.restoreHistory([]json.RawMessage{assistant, toolResult})
	if len(tui.checklist) != 3 {
		t.Fatalf("restored checklist = %+v, want 3 items", tui.checklist)
	}
	if len(tui.items) != 0 {
		t.Fatalf("restored checklist leaked into transcript: %+v", tui.items)
	}
	rows := boxRows(tui.frame())
	if got := rows[tui.height-2]; !strings.Contains(got, "1/3") || tui.checklistHit.row != tui.height-2 {
		t.Fatalf("restored badge missing from the top border: row=%q hit=%+v", got, tui.checklistHit)
	}
	tui.toggleChecklist()
	popup := allRows(boxRows(tui.frame()), tui.height)
	for _, want := range []string{"Design", "Build", "Verify"} {
		if !strings.Contains(popup, want) {
			t.Errorf("restored popup missing %q:\n%s", want, popup)
		}
	}
}

func TestChecklistRestoreSkipsFullyCompleted(t *testing.T) {
	historyPair := func(id string, todos []checklistItem) []json.RawMessage {
		args, _ := json.Marshal(map[string]any{"todos": todos})
		assistant, _ := json.Marshal(map[string]any{
			"role": "assistant",
			"content": []map[string]any{{
				"type": "toolCall", "id": id, "name": "checklist", "arguments": json.RawMessage(args),
			}},
		})
		result, _ := json.Marshal(map[string]any{
			"role":       "toolResult",
			"toolCallId": id,
			"toolName":   "checklist",
			"details":    map[string]any{"todos": todos},
			"isError":    false,
		})
		return []json.RawMessage{assistant, result}
	}
	steps := func(n, done int) []checklistItem {
		items := make([]checklistItem, n)
		for i := range items {
			status := "pending"
			if i < done {
				status = "completed"
			}
			items[i] = checklistItem{Text: "Item " + string(rune('A'+i)), Status: status}
		}
		return items
	}
	newTUI := func() *tui { return &tui{width: 100, height: 24, model: "m"} }

	tui := newTUI()
	tui.restoreHistory(historyPair("c-pending", steps(5, 0)))
	if len(tui.checklist) != 5 {
		t.Fatalf("restored 0/5 checklist = %+v, want 5 items", tui.checklist)
	}
	rows := boxRows(tui.frame())
	if got := rows[tui.height-2]; !strings.Contains(got, "0/5") || tui.checklistHit.row != tui.height-2 {
		t.Fatalf("restored 0/5 badge = %q, hit=%+v", got, tui.checklistHit)
	}

	tui = newTUI()
	tui.restoreHistory(historyPair("c-done", steps(5, 5)))
	if len(tui.checklist) != 0 || tui.checklistOpen {
		t.Fatalf("fully completed checklist was restored: %+v open=%v", tui.checklist, tui.checklistOpen)
	}
	rows = boxRows(tui.frame())
	if got := rows[tui.height-2]; strings.Contains(got, "5/5") || tui.checklistHit.row != 0 {
		t.Fatalf("fully completed badge still visible: row=%q hit=%+v", got, tui.checklistHit)
	}

	tui = newTUI()
	tui.restoreHistory(append(historyPair("c-old-partial", steps(3, 1)), historyPair("c-finished", steps(3, 3))...))
	if len(tui.checklist) != 0 {
		t.Fatalf("later completed checklist did not clear earlier unfinished one: %+v", tui.checklist)
	}

	tui = newTUI()
	tui.restoreHistory(append(historyPair("c-old-done", steps(3, 3)), historyPair("c-new-partial", steps(3, 1))...))
	if len(tui.checklist) != 3 {
		t.Fatalf("later unfinished checklist was not restored: %+v", tui.checklist)
	}
	rows = boxRows(tui.frame())
	if got := rows[tui.height-2]; !strings.Contains(got, "1/3") || tui.checklistHit.row != tui.height-2 {
		t.Fatalf("restored 1/3 badge = %q, hit=%+v", got, tui.checklistHit)
	}
}

func TestChecklistBadgeOnTopBorderFitsWidths(t *testing.T) {
	base := time.Date(2026, 12, 19, 7, 0, 0, 0, time.UTC)
	todos := []checklistItem{
		{Text: "Read", Status: "completed"},
		{Text: "Write", Status: "completed"},
		{Text: "Test", Status: "completed"},
		{Text: "Ship", Status: "completed"},
	}
	for _, w := range []int{24, 32, 40, 60, 100} {
		tui := &tui{
			width: w, height: 20, model: "deepseek-v4.1-flash-1214 · OpenKodo",
			busy: true, streaming: true, thinkStarted: base,
			now:       func() time.Time { return base.Add(2 * time.Second) },
			checklist: todos,
		}
		rows := frameSegments(tui.frame())
		for row, parts := range rows {
			used := 0
			for _, s := range parts {
				used += sweet.DisplayWidth(s)
			}
			if used > w {
				t.Errorf("width %d row %d is %d cells: %q", w, row, used, strings.Join(parts, ""))
			}
		}
		top := strings.Join(rows[tui.height-2], "")
		if !strings.Contains(top, "4/4") || !strings.Contains(top, "╭") || !strings.Contains(top, "╮") {
			t.Errorf("width %d: top border = %q, want 4/4 inside the composer border", w, top)
		}
		if tui.checklistHit.row != tui.height-2 {
			t.Errorf("width %d: checklistHit = %+v, want row %d", w, tui.checklistHit, tui.height-2)
		}
	}
}

func TestChecklistNestedCodemodeCallUpdatesState(t *testing.T) {
	tui := &tui{width: 100, height: 24, model: "m"}
	parentArgs := json.RawMessage(`{"code":"const r = await tools.checklist({ todos: [...] }); text(r);"}`)
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolCallID: "code-1", ToolName: "codemode", Args: parentArgs})

	todos := []checklistItem{
		{Text: "Find the cause", Status: "completed"},
		{Text: "Fix nested handling", Status: "in_progress"},
		{Text: "Verify the badge", Status: "pending"},
	}
	args, _ := json.Marshal(map[string]any{"todos": todos})
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolCallID: "code-1/1", ParentToolCallID: "code-1", ToolName: "checklist", Args: args})
	if len(tui.checklist) != 0 {
		t.Fatalf("nested checklist start already changed state: %+v", tui.checklist)
	}
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "code-1/1", ParentToolCallID: "code-1", ToolName: "checklist", Result: checklistEventResult(t, todos)})
	if len(tui.checklist) != 3 {
		t.Fatalf("nested checklist = %+v, want 3 items", tui.checklist)
	}
	if len(tui.items) != 1 || tui.items[0].kind != itemToolGroup || len(tui.items[0].tools) != 1 || tui.items[0].tools[0].name != "codemode" {
		t.Fatalf("nested checklist leaked into transcript: %+v", tui.items)
	}
	if n := len(tui.items[0].tools[0].children); n != 0 {
		t.Fatalf("nested checklist was listed as a child op: %d", n)
	}
	rows := boxRows(tui.frame())
	badgeRow := tui.height - 2
	if got := rows[badgeRow]; !strings.Contains(got, "1/3") || tui.checklistHit.row != badgeRow {
		t.Fatalf("top border after nested call = %q, hit=%+v, want 1/3 on the border", got, tui.checklistHit)
	}
	checklistClick(tui, tui.checklistHit.x1, tui.checklistHit.row)
	if !tui.checklistOpen {
		t.Fatal("badge from nested checklist call did not open the popup")
	}
	popup := allRows(boxRows(tui.frame()), tui.height)
	for _, want := range []string{"Find the cause", "Fix nested handling", "Verify the badge"} {
		if !strings.Contains(popup, want) {
			t.Errorf("nested checklist popup missing %q:\n%s", want, popup)
		}
	}
}

func TestChecklistRestoresNestedCodemodeCall(t *testing.T) {
	parentArgs := json.RawMessage(`{"code":"const r = await tools.checklist({ todos: [...] }); text(r);"}`)
	assistant, _ := json.Marshal(map[string]any{
		"role": "assistant",
		"content": []map[string]any{{
			"type": "toolCall", "id": "call-code", "name": "codemode", "arguments": parentArgs,
		}},
	})
	nestedArgs := map[string]any{"todos": []map[string]any{
		{"text": "Find the cause", "status": "completed"},
		{"text": "Fix nested handling", "status": "in_progress"},
		{"text": "Verify the badge", "status": "pending"},
	}}
	toolResult, _ := json.Marshal(map[string]any{
		"role":       "toolResult",
		"toolCallId": "call-code",
		"toolName":   "codemode",
		"content":    []map[string]any{{"type": "text", "text": "Checklist 1/3 completed."}},
		"details": map[string]any{"calls": []map[string]any{{
			"id": "call-code/1", "name": "checklist",
			"args": "{\"todos\":[]}", "status": "ok",
		}}},
		"nestedCalls": map[string]any{
			"calls": []map[string]any{{
				"id": "call-code/1", "name": "checklist", "status": "ok",
				"arguments": nestedArgs, "durationMs": 9,
			}},
			"complete": true,
		},
		"isError": false,
	})
	tui := &tui{width: 100, height: 24, model: "m"}
	tui.restoreHistory([]json.RawMessage{assistant, toolResult})
	if len(tui.checklist) != 3 {
		t.Fatalf("restored nested checklist = %+v, want 3 items", tui.checklist)
	}
	rows := boxRows(tui.frame())
	if got := rows[tui.height-2]; !strings.Contains(got, "1/3") || tui.checklistHit.row != tui.height-2 {
		t.Fatalf("restored nested badge missing from the top border: row=%q hit=%+v", got, tui.checklistHit)
	}
	tui.toggleChecklist()
	popup := allRows(boxRows(tui.frame()), tui.height)
	for _, want := range []string{"Find the cause", "Fix nested handling", "Verify the badge"} {
		if !strings.Contains(popup, want) {
			t.Errorf("restored nested popup missing %q:\n%s", want, popup)
		}
	}
}

func TestChecklistAutoCompletesOnNormalFinalAnswer(t *testing.T) {
	todos := []checklistItem{
		{Text: "Read code", Status: "in_progress"},
		{Text: "Implement fix", Status: "pending"},
		{Text: "Run tests", Status: "pending"},
		{Text: "Report result", Status: "pending"},
	}
	tui := &tui{width: 100, height: 24, model: "m"}
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolName: "checklist", Result: checklistEventResult(t, todos)})
	rows := boxRows(tui.frame())
	if got := rows[tui.height-2]; !strings.Contains(got, "0/4") {
		t.Fatalf("badge before final answer = %q, want 0/4", got)
	}
	final, _ := json.Marshal(map[string]any{
		"role": "assistant", "stopReason": "stop",
		"content": []map[string]any{{"type": "text", "text": "Done."}},
	})
	tui.onEvent(sweet.Record{Type: "message_end", Message: final})
	if done, total := checklistCounts(tui.checklist); done != total || total != 4 {
		t.Fatalf("counts after final answer = %d/%d, want 4/4", done, total)
	}
	for i, it := range tui.checklist {
		if it.Status != "completed" {
			t.Errorf("item %d status = %q, want completed", i, it.Status)
		}
	}
	rows = boxRows(tui.frame())
	if got := rows[tui.height-2]; !strings.Contains(got, "4/4") {
		t.Errorf("badge after final answer = %q, want 4/4", got)
	}
	tui.toggleChecklist()
	popup := allRows(boxRows(tui.frame()), tui.height)
	if strings.Count(popup, "✓") < 4 {
		t.Errorf("completed popup missing checkmarks:\n%s", popup)
	}
}

func TestChecklistAutoCompletionSkipsUnfinishedOutcomes(t *testing.T) {
	cases := []struct {
		name    string
		message string
	}{
		{"aborted", `{"role":"assistant","stopReason":"aborted","content":[{"type":"text","text":"Stopped."}]}`},
		{"error", `{"role":"assistant","stopReason":"error","errorMessage":"boom","content":[{"type":"text","text":"Failed."}]}`},
		{"length", `{"role":"assistant","stopReason":"length","content":[{"type":"text","text":"Truncated."}]}`},
		{"tool-use", `{"role":"assistant","stopReason":"toolUse","content":[{"type":"text","text":"Working."},{"type":"toolCall","id":"c1","name":"codemode","arguments":{}}]}`},
		{"stop-with-tool-call", `{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"Working."},{"type":"toolCall","id":"c1","name":"codemode","arguments":{}}]}`},
	}
	todos := []checklistItem{
		{Text: "Read code", Status: "in_progress"},
		{Text: "Run tests", Status: "pending"},
	}
	for _, tc := range cases {
		tui := &tui{width: 100, height: 24, model: "m"}
		tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolName: "checklist", Result: checklistEventResult(t, todos)})
		tui.onEvent(sweet.Record{Type: "message_end", Message: json.RawMessage(tc.message)})
		if done, total := checklistCounts(tui.checklist); done != 0 || total != 2 {
			t.Errorf("%s: counts = %d/%d, want 0/2", tc.name, done, total)
		}
		if tui.checklist[0].Status != "in_progress" || tui.checklist[1].Status != "pending" {
			t.Errorf("%s: statuses changed to %+v", tc.name, tui.checklist)
		}
		rows := boxRows(tui.frame())
		if got := rows[tui.height-2]; !strings.Contains(got, "0/2") {
			t.Errorf("%s: badge = %q, want 0/2", tc.name, got)
		}
	}
}

func TestChecklistRestoreHonorsNormalFinalAnswer(t *testing.T) {
	incomplete := []checklistItem{
		{Text: "Read code", Status: "in_progress"},
		{Text: "Run tests", Status: "pending"},
	}
	toolCall, _ := json.Marshal(map[string]any{
		"role": "assistant", "stopReason": "toolUse",
		"content": []map[string]any{{
			"type": "toolCall", "id": "call-chk", "name": "checklist",
			"arguments": map[string]any{"todos": incomplete},
		}},
	})
	toolResult, _ := json.Marshal(map[string]any{
		"role": "toolResult", "toolCallId": "call-chk", "toolName": "checklist",
		"details": map[string]any{"todos": incomplete}, "isError": false,
	})
	answer := func(stopReason string) json.RawMessage {
		raw, _ := json.Marshal(map[string]any{
			"role": "assistant", "stopReason": stopReason,
			"content": []map[string]any{{"type": "text", "text": "Done."}},
		})
		return raw
	}

	finished := &tui{width: 100, height: 24, model: "m"}
	finished.restoreHistory([]json.RawMessage{toolCall, toolResult, answer("stop")})
	if len(finished.checklist) != 0 {
		t.Fatalf("normal final answer restored stale checklist: %+v", finished.checklist)
	}
	rows := boxRows(finished.frame())
	if got := rows[finished.height-2]; strings.Contains(got, "0/2") {
		t.Fatalf("finished session restored unfinished badge: %q", got)
	}

	interrupted := &tui{width: 100, height: 24, model: "m"}
	interrupted.restoreHistory([]json.RawMessage{toolCall, toolResult, answer("aborted")})
	if len(interrupted.checklist) != 2 {
		t.Fatalf("aborted session checklist = %+v, want 2 unfinished items", interrupted.checklist)
	}
	rows = boxRows(interrupted.frame())
	if got := rows[interrupted.height-2]; !strings.Contains(got, "0/2") {
		t.Fatalf("aborted session badge = %q, want 0/2", got)
	}
}

func TestChecklistPayloadShapes(t *testing.T) {
	for _, raw := range []string{
		`{"todos":[{"text":" A ","status":"completed"}]}`,
		`{"details":{"todos":[{"text":" A ","status":"completed"}]}}`,
	} {
		items, ok := parseChecklistPayload(json.RawMessage(raw))
		if !ok || len(items) != 1 || items[0].Text != "A" || items[0].Status != "completed" {
			t.Fatalf("parseChecklistPayload(%s) = %+v, %v", raw, items, ok)
		}
	}
	if items, ok := parseChecklistPayload(json.RawMessage(`{"todos":[]}`)); !ok || len(items) != 0 {
		t.Fatalf("empty todos = %+v, %v; want an explicit clear", items, ok)
	}
	for _, raw := range []string{`{"details":{}}`, `{"error":"x"}`, `not json`, ``} {
		if items, ok := parseChecklistPayload(json.RawMessage(raw)); ok {
			t.Fatalf("parseChecklistPayload(%s) = %+v; want no checklist", raw, items)
		}
	}
}
