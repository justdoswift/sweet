package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestScanHistoryMessageMatchesUnmarshal(t *testing.T) {
	cases := []string{
		`{"role":"user","content":"plain"}`,
		`{"role":"user","content":[{"type":"text","text":"line\n\"quoted\" \\ backslash 中文"}]}`,
		`{"role":"assistant","content":[{"type":"text","text":"answer"},{"type":"toolCall","id":"t1","name":"codemode","arguments":{"code":"return 1 == 1"}}],"stopReason":"stop","usage":{"totalTokens":1234}}`,
		`{"role":"toolResult","toolCallId":"t1","toolName":"codemode","content":[{"type":"text","text":"big"}],"details":{"todos":[{"text":"done","status":"completed"}]},"isError":false,"nestedCalls":[{"name":"checklist","status":"completed","arguments":{"todos":[]}}]}`,
		`{"content":"before","role":"note"} `,
	}
	for _, raw := range cases {
		var old historyMessage
		if err := json.Unmarshal([]byte(raw), &old); err != nil {
			t.Fatalf("json.Unmarshal(%q): %v", raw, err)
		}
		got, ok := scanHistoryMessage([]byte(raw))
		if !ok {
			t.Fatalf("scanHistoryMessage(%q) failed", raw)
		}
		if got.Role != old.Role || got.StopReason != old.StopReason || got.ToolCallID != old.ToolCallID ||
			got.ToolName != old.ToolName || got.IsError != old.IsError {
			t.Fatalf("string/bool fields differ for %q: got %+v want %+v", raw, got, old)
		}
		if (got.Usage == nil) != (old.Usage == nil) {
			t.Fatalf("usage nil differs for %q", raw)
		}
		if got.Usage != nil && got.Usage.TotalTokens != old.Usage.TotalTokens {
			t.Fatalf("usage differs for %q: got %+v want %+v", raw, got.Usage, old.Usage)
		}
		for _, field := range []struct {
			name     string
			got, old json.RawMessage
		}{
			{"content", got.Content, old.Content},
			{"details", got.Details, old.Details},
			{"nestedCalls", got.NestedCalls, old.NestedCalls},
		} {
			if len(field.old) == 0 {
				if len(field.got) != 0 {
					t.Fatalf("%s: got %q want empty", field.name, field.got)
				}
				continue
			}
			var gv, ov any
			if err := json.Unmarshal(field.got, &gv); err != nil {
				t.Fatalf("%s invalid got %q: %v", field.name, field.got, err)
			}
			if err := json.Unmarshal(field.old, &ov); err != nil {
				t.Fatalf("%s invalid old: %v", field.name, err)
			}
			if !reflect.DeepEqual(gv, ov) {
				t.Fatalf("%s differs: got %#v want %#v", field.name, gv, ov)
			}
		}
	}
	for _, bad := range []string{``, `{`, `{"role":1}`, `{"role":"user"} trailing`, `{"role":"user","content":"x"`} {
		if _, ok := scanHistoryMessage([]byte(bad)); ok {
			t.Fatalf("scan accepted malformed %q", bad)
		}
	}
}

func TestTopLevelMessageValueFastPathAndFallback(t *testing.T) {
	line := []byte(`{"type":"message","id":"m1","parentId":null,"timestamp":"t","message":{"role":"user","content":"hi there"}}`)
	got, ok := topLevelMessageValue(line)
	if !ok {
		t.Fatal("expected fast path")
	}
	var want struct {
		Message json.RawMessage `json:"message"`
	}
	if err := json.Unmarshal(line, &want); err != nil {
		t.Fatal(err)
	}
	var gv, wv any
	if err := json.Unmarshal(got, &gv); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want.Message, &wv); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gv, wv) {
		t.Fatalf("message mismatch: got %s want %s", got, want.Message)
	}
	if _, ok := topLevelMessageValue([]byte(`{"type":"message","message":{"role":"user"},"id":"m1"}`)); ok {
		t.Fatal("expected fallback for message before another field")
	}
}

func TestParseSessionMetaPrefix(t *testing.T) {
	typ, id, parent, ok := parseSessionMetaPrefix([]byte(`{"type":"message","id":"m2","parentId":"m1","timestamp":"t","message":{"role":"user","content":"`))
	if !ok || typ != "message" || id != "m2" || parent != "m1" {
		t.Fatalf("got %q %q %q ok=%v", typ, id, parent, ok)
	}
	typ, id, parent, ok = parseSessionMetaPrefix([]byte(`{"type":"model_change","id":"m0","parentId":null,"timestamp":"t"}`))
	if !ok || typ != "model_change" || id != "m0" || parent != "" {
		t.Fatalf("null parent: got %q %q %q ok=%v", typ, id, parent, ok)
	}
	if _, _, _, ok := parseSessionMetaPrefix([]byte(`{"type":"session","version":3,"id":"s1"}`)); ok {
		t.Fatal("session line without parentId should use fallback")
	}
	if _, _, _, ok := parseSessionMetaPrefix([]byte(`{"message":{"x":1},"type":"message"}`)); ok {
		t.Fatal("missing metadata should use fallback")
	}
}
