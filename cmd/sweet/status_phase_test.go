package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

// TestStatusPhasesAndNoEllipsis walks a turn through the footer phases so
// sending and waiting for the model are not mislabeled as thinking, and every
// status label stays free of an ellipsis.
func TestStatusPhasesAndNoEllipsis(t *testing.T) {
	base := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	now := base
	tui := &tui{width: 80, streamIdx: -1, thinkIdx: -1, now: func() time.Time { return now }}
	want := func(step, label string) {
		t.Helper()
		got := tui.status()
		if got != label+" · 0秒" {
			t.Fatalf("%s status = %q, want %q", step, got, label+" · 0秒")
		}
		if strings.Contains(got, "…") || strings.Contains(got, "...") {
			t.Fatalf("%s status has an ellipsis: %q", step, got)
		}
	}

	tui.beginTurn("hello")
	want("sending", "正在发送")
	tui.onResponse(cmdResult{kind: "prompt", resp: sweet.Record{Success: true, Data: json.RawMessage(`{"disposition":"started"}`)}})
	want("accepted", "正在等待模型响应")
	tui.onEvent(sweet.Record{Type: "message_start", Message: json.RawMessage(`{"role":"assistant"}`)})
	want("message_start", "正在等待模型响应")
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "thinking_start"}})
	want("thinking", "正在思考")
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "text_delta", Delta: "Hi"}})
	want("answering", "正在回答")
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "toolcall_start", ToolName: "bash"}})
	want("calling", "正在调用 bash")
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolName: "bash", ToolCallID: "c1", Args: json.RawMessage(`{"command":"ls"}`)})
	want("tool", "正在运行 bash")
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolName: "bash", ToolCallID: "c1"})
	want("next step", "正在思考下一步")
	tui.onEvent(sweet.Record{Type: "message_update", AssistantMessageEvent: &sweet.AssistantEvent{Type: "retry", Attempt: 2}})
	want("retrying", "正在重试（第 2 次）")

	lines := (&item{kind: itemThinking}).render(80, false)
	thinking := lineText(lines[0])
	if !strings.Contains(thinking, "正在思考") || strings.Contains(thinking, "…") || strings.Contains(thinking, "...") {
		t.Fatalf("thinking row = %q, want 正在思考 without ellipsis", thinking)
	}
}
