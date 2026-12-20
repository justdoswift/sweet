package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/justdoswift/sweet/sweet"
)

func screenTextLines(view *tui) []string {
	view.frame()
	out := make([]string, 0, view.height)
	for row := 1; row <= view.height; row++ {
		out = append(out, strings.TrimSpace(lineText(view.screen[row])))
	}
	return out
}

func isDividerRow(line string) bool {
	return line != "" && strings.Trim(line, "─") == ""
}

func dividerRowCount(lines []string) int {
	n := 0
	for _, line := range lines {
		if isDividerRow(line) {
			n++
		}
	}
	return n
}

func findRow(lines []string, text string) int {
	for i, line := range lines {
		if strings.Contains(line, text) {
			return i
		}
	}
	return -1
}

func findDividerRow(lines []string) int {
	for i, line := range lines {
		if isDividerRow(line) {
			return i
		}
	}
	return -1
}

func TestConclusionDividerOnlyAfterProcess(t *testing.T) {
	view := &tui{
		width: 100, height: 30, model: "m",
		items: []item{
			{kind: itemUser, text: "do the task"},
			{kind: itemAssistant, text: "checking files"},
			{kind: itemToolGroup, tools: []toolCall{{name: "bash", ops: []toolOp{{name: "bash"}}}}},
			{kind: itemAssistant, text: "the final answer", conclusion: true},
		},
	}
	lines := screenTextLines(view)
	if got := dividerRowCount(lines); got != 1 {
		t.Fatalf("divider row count = %d, want 1:\n%s", got, strings.Join(lines, "\n"))
	}
	pi, di, ci := findRow(lines, "checking files"), findDividerRow(lines), findRow(lines, "the final answer")
	if pi < 0 || di < 0 || ci < 0 || !(pi < di && di < ci) {
		t.Fatalf("divider is not between progress and conclusion: progress=%d divider=%d conclusion=%d\n%s", pi, di, ci, strings.Join(lines, "\n"))
	}

	// A quick answer with no process above it stays unadorned.
	simple := &tui{
		width: 100, height: 30, model: "m",
		items: []item{
			{kind: itemUser, text: "hi"},
			{kind: itemAssistant, text: "hello", conclusion: true},
		},
	}
	if got := dividerRowCount(screenTextLines(simple)); got != 0 {
		t.Fatalf("simple answer has %d dividers, want 0", got)
	}
}

func TestConclusionDividerSpansFullContentWidth(t *testing.T) {
	for _, width := range []int{40, 80, 100, 200} {
		left, contentW := contentGeometry(width)
		view := &tui{
			width: width, height: 30, model: "m",
			items: []item{
				{kind: itemUser, text: "do the task"},
				{kind: itemToolGroup, tools: []toolCall{{name: "bash", ops: []toolOp{{name: "bash"}}}}},
				{kind: itemAssistant, text: "the final answer", conclusion: true},
			},
		}
		view.frame()
		want := strings.Repeat(" ", left) + strings.Repeat("─", contentW)
		found := false
		for row := 1; row <= view.height; row++ {
			raw := strings.TrimRight(lineText(view.screen[row]), " ")
			if strings.TrimSpace(raw) == strings.Repeat("─", contentW) {
				if raw != want {
					t.Fatalf("width %d divider is misaligned: got %d leading spaces, want %d\n%s", width, len(raw)-len(strings.TrimLeft(raw, " ")), left, raw)
				}
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("width %d has no %d-cell divider:\n%s", width, contentW, strings.Join(screenTextLines(view), "\n"))
		}
	}
}

func TestMessageEndMarksOnlyFinalAssistantAsConclusion(t *testing.T) {
	view := &tui{width: 100, height: 30, model: "m", streamIdx: -1, thinkIdx: -1}
	view.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "text_delta", Delta: "checking files"}})
	view.onEvent(sweet.Record{Type: "message_end", Message: []byte("{\"role\":\"assistant\",\"stopReason\":\"toolUse\",\"content\":[{\"type\":\"text\",\"text\":\"checking files\"},{\"type\":\"toolCall\",\"id\":\"c1\",\"name\":\"bash\"}]}")})
	view.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "bash", ToolCallID: "c1"})
	view.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "c1"})
	view.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "text_delta", Delta: "the final answer"}})
	view.onEvent(sweet.Record{Type: "message_end", Message: []byte("{\"role\":\"assistant\",\"stopReason\":\"stop\",\"content\":[{\"type\":\"text\",\"text\":\"the final answer\"}]}")})

	var assistants []item
	for _, it := range view.items {
		if it.kind == itemAssistant {
			assistants = append(assistants, it)
		}
	}
	if len(assistants) != 2 {
		t.Fatalf("assistant items = %+v, want 2", view.items)
	}
	if assistants[0].conclusion {
		t.Fatal("a progress update with a tool call must not be marked as a conclusion")
	}
	if !assistants[1].conclusion {
		t.Fatal("final stop answer was not marked as a conclusion")
	}
	lines := screenTextLines(view)
	if got := dividerRowCount(lines); got != 1 {
		t.Fatalf("divider row count in live frame = %d, want 1:\n%s", got, strings.Join(lines, "\n"))
	}
	pi, di, ci := findRow(lines, "checking files"), findDividerRow(lines), findRow(lines, "the final answer")
	if pi < 0 || di < 0 || ci < 0 || !(pi < di && di < ci) {
		t.Fatalf("live divider is not between progress and conclusion: progress=%d divider=%d conclusion=%d\n%s", pi, di, ci, strings.Join(lines, "\n"))
	}
}

func TestRestoreHistoryPutsDividerAboveFinalConclusion(t *testing.T) {
	raw := []string{
		"{\"role\":\"user\",\"content\":\"do it\"}",
		"{\"role\":\"assistant\",\"stopReason\":\"toolUse\",\"content\":[{\"type\":\"text\",\"text\":\"checking files\"},{\"type\":\"toolCall\",\"id\":\"c1\",\"name\":\"bash\",\"arguments\":{\"command\":\"ls\"}}]}",
		"{\"role\":\"toolResult\",\"toolCallId\":\"c1\",\"toolName\":\"bash\",\"content\":[{\"type\":\"text\",\"text\":\"ok\"}]}",
		"{\"role\":\"assistant\",\"stopReason\":\"stop\",\"content\":[{\"type\":\"text\",\"text\":\"the final answer\"}]}",
	}
	var msgs []json.RawMessage
	for _, r := range raw {
		msgs = append(msgs, json.RawMessage(r))
	}
	view := &tui{width: 100, height: 30, model: "m"}
	view.restoreHistory(msgs)
	var assistants []item
	for _, it := range view.items {
		if it.kind == itemAssistant {
			assistants = append(assistants, it)
		}
	}
	if len(assistants) != 2 || assistants[0].conclusion || !assistants[1].conclusion {
		t.Fatalf("restored assistant items = %+v", assistants)
	}
	lines := screenTextLines(view)
	if got := dividerRowCount(lines); got != 1 {
		t.Fatalf("divider row count in restored frame = %d, want 1:\n%s", got, strings.Join(lines, "\n"))
	}
	pi, di, ci := findRow(lines, "checking files"), findDividerRow(lines), findRow(lines, "the final answer")
	if pi < 0 || di < 0 || ci < 0 || !(pi < di && di < ci) {
		t.Fatalf("restored divider is not between progress and conclusion: progress=%d divider=%d conclusion=%d\n%s", pi, di, ci, strings.Join(lines, "\n"))
	}
}
