package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/justdoswift/sweet/sweet"
)

func TestTraceCompactSkipsStreamUpdates(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_LOG_DIR", dir)
	t.Setenv("SWEET_LOG", "1")
	t.Setenv("SWEET_TRACE_STREAM", "")
	tr := newSessionTrace("test")
	if tr == nil {
		t.Fatal("newSessionTrace returned nil")
	}
	for i := 0; i < 5; i++ {
		tr.event(sweet.Record{Type: "message_update", Raw: json.RawMessage(`{"type":"message_update","delta":"x"}`)})
	}
	tr.event(sweet.Record{Type: "message_start", Raw: json.RawMessage(`{"type":"message_start"}`)})
	tr.close()
	data, err := os.ReadFile(tr.Path())
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, `"type":"message_update"`) {
		t.Fatal("compact trace kept a message_update snapshot")
	}
	if !strings.Contains(text, `"type":"message_start"`) {
		t.Fatal("compact trace dropped message_start")
	}
	if !strings.Contains(text, `"stream_updates_skipped":5`) {
		t.Fatal("compact trace did not report skipped stream updates")
	}
	if !strings.Contains(text, `"type":"trace_end"`) {
		t.Fatal("buffered trace was not flushed on close")
	}
}

func TestTraceCompactsDuplicateMessagePayloads(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_LOG_DIR", dir)
	t.Setenv("SWEET_LOG", "1")
	t.Setenv("SWEET_TRACE_STREAM", "")
	tr := newSessionTrace("test")
	if tr == nil {
		t.Fatal("newSessionTrace returned nil")
	}
	tr.event(sweet.Record{Type: "message_start", Raw: json.RawMessage(`{"type":"message_start","message":{"role":"assistant","content":[{"type":"text","text":"hi"}]}}`)})
	tr.event(sweet.Record{Type: "turn_end", Raw: json.RawMessage(`{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":"dup"}],"usage":{"input":1}},"toolResults":[{"toolName":"bash"}]}`)})
	tr.event(sweet.Record{Type: "agent_end", Raw: json.RawMessage(`{"type":"agent_end","messages":[{"role":"user"},{"role":"assistant"}],"willRetry":false}`)})
	tr.event(sweet.Record{Type: "message_end", Raw: json.RawMessage(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"final"}]}}`)})
	tr.close()
	data, err := os.ReadFile(tr.Path())
	if err != nil {
		t.Fatal(err)
	}
	events := map[string]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var rec struct {
			Type  string         `json:"type"`
			Event map[string]any `json:"event"`
		}
		if json.Unmarshal([]byte(line), &rec) == nil && rec.Type == "event" {
			events[rec.Event["type"].(string)] = rec.Event
		}
	}
	startMsg := events["message_start"]["message"].(map[string]any)
	if _, ok := startMsg["content"]; ok {
		t.Fatal("message_start kept duplicate content")
	}
	turn := events["turn_end"]
	if _, ok := turn["toolResults"]; ok {
		t.Fatal("turn_end kept duplicate toolResults")
	}
	if turn["message"].(map[string]any)["usage"] == nil {
		t.Fatal("turn_end lost usage metadata")
	}
	if _, ok := events["agent_end"]["messages"]; ok {
		t.Fatal("agent_end kept duplicate messages")
	}
	if events["agent_end"]["messages_omitted"].(float64) != 2 {
		t.Fatal("agent_end omitted count wrong")
	}
	endMsg := events["message_end"]["message"].(map[string]any)
	if endMsg["content"] == nil {
		t.Fatal("message_end lost final content")
	}
}

func TestTraceFullStreamKeepsUpdates(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_LOG_DIR", dir)
	t.Setenv("SWEET_LOG", "1")
	t.Setenv("SWEET_TRACE_STREAM", "full")
	tr := newSessionTrace("test")
	if tr == nil {
		t.Fatal("newSessionTrace returned nil")
	}
	tr.event(sweet.Record{Type: "message_update", Raw: json.RawMessage(`{"type":"message_update","delta":"x"}`)})
	tr.close()
	data, err := os.ReadFile(tr.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"type":"message_update"`) {
		t.Fatal("full trace dropped a message_update snapshot")
	}
}
