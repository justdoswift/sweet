package sweet

import (
	"encoding/json"
	"strings"
	"testing"
)

func probeStreamUpdateLine() []byte {
	text := strings.Repeat("流式快照内容", 200)
	ev := map[string]any{
		"type": "message_update",
		"message": map[string]any{
			"role":    "assistant",
			"content": []map[string]any{{"type": "text", "text": text}},
		},
		"assistantMessageEvent": map[string]any{
			"type":         "text_delta",
			"contentIndex": 2,
			"delta":        "新片段",
			"content":      "累计内容",
			"toolName":     "read",
			"reason":       "test",
			"partial": map[string]any{
				"role":    "assistant",
				"content": []map[string]any{{"type": "text", "text": text}},
			},
		},
		"usage": map[string]any{"input": 100, "output": 20, "totalTokens": 120},
	}
	line, err := json.Marshal(ev)
	if err != nil {
		panic(err)
	}
	return line
}

func TestDecodeMessageUpdateFastSkipsSnapshots(t *testing.T) {
	line := probeStreamUpdateLine()
	rec, ok := decodeMessageUpdateFast(line)
	if !ok {
		t.Fatal("message_update did not take the fast path")
	}
	if rec.Type != "message_update" || rec.AssistantMessageEvent == nil {
		t.Fatalf("record = %+v", rec)
	}
	ev := rec.AssistantMessageEvent
	if ev.Type != "text_delta" || ev.ContentIndex != 2 || ev.Delta != "新片段" ||
		ev.Content != "累计内容" || ev.ToolName != "read" || ev.Reason != "test" {
		t.Fatalf("assistant event = %+v", ev)
	}
	if rec.Usage == nil || rec.Usage.TotalTokens != 120 || rec.Usage.Input != 100 || rec.Usage.Output != 20 {
		t.Fatalf("usage = %+v", rec.Usage)
	}
	if len(rec.Message) != 0 || len(rec.Raw) != 0 {
		t.Fatalf("fast path copied snapshots: message=%d raw=%d", len(rec.Message), len(rec.Raw))
	}
}

func TestDecodeMessageUpdateKeepsRawForFullTrace(t *testing.T) {
	line := probeStreamUpdateLine()
	rec, ok := decodeClientRecord(line, true)
	if !ok {
		t.Fatal("full-trace decode failed")
	}
	if rec.AssistantMessageEvent == nil || rec.AssistantMessageEvent.Delta != "新片段" {
		t.Fatalf("assistant event = %+v", rec.AssistantMessageEvent)
	}
	if string(rec.Raw) != string(line) {
		t.Fatalf("full-trace raw line changed: got %d bytes, want %d", len(rec.Raw), len(line))
	}
	if len(rec.Message) != 0 {
		t.Fatalf("message_update kept duplicate message snapshot: %d bytes", len(rec.Message))
	}
}

func TestDecodeNonStreamRecordKeepsMessageAndRaw(t *testing.T) {
	line := []byte("{\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"content\":[]}}")
	rec, ok := decodeClientRecord(line, false)
	if !ok {
		t.Fatal("message_end decode failed")
	}
	if rec.Type != "message_end" || len(rec.Message) == 0 || string(rec.Raw) != string(line) {
		t.Fatalf("record = %+v", rec)
	}
}

func TestDecodeMessageUpdateFallsBackWhenMalformed(t *testing.T) {
	line := []byte("{\"type\":\"message_update\",\"assistantMessageEvent\":{\"type\":\"text_delta\",\"delta\":\"ok\"}}")
	if rec, ok := decodeMessageUpdateFast(line); !ok || rec.AssistantMessageEvent == nil || rec.AssistantMessageEvent.Delta != "ok" {
		t.Fatalf("valid small update failed fast decode: %+v, %v", rec, ok)
	}
	malformed := []byte("{\"type\":\"message_update\",\"assistantMessageEvent\":\"bad\"}")
	if rec, ok := decodeClientRecord(malformed, false); ok {
		t.Fatalf("malformed nested event should be dropped like before: %+v", rec)
	}
}
