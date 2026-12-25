package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

func noteTexts(tui *tui) []string {
	var out []string
	for _, it := range tui.items {
		if it.kind == itemNote {
			out = append(out, it.text)
		}
	}
	return out
}

func hasNoteContaining(tui *tui, want string) int {
	n := 0
	for _, s := range noteTexts(tui) {
		if strings.Contains(s, want) {
			n++
		}
	}
	return n
}

func newErrorTui() *tui {
	return &tui{width: 100, streamIdx: -1, thinkIdx: -1, now: func() time.Time { return time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC) }}
}

func TestRetryableModelErrorWaitsForSuccess(t *testing.T) {
	tui := newErrorTui()
	tui.beginTurn("hi")
	tui.onEvent(sweet.Record{Type: "message_end", Message: json.RawMessage(`{"role":"assistant","stopReason":"error","errorMessage":"529 overloaded"}`)})
	if hasNoteContaining(tui, "错误：") != 0 {
		t.Fatalf("retryable error was written immediately: %v", noteTexts(tui))
	}
	tui.onEvent(sweet.Record{Type: "auto_retry_start", Attempt: 1, MaxAttempts: 3, ErrorMessage: "529 overloaded"})
	if got := tui.status(); !strings.HasPrefix(got, "正在重试（第 1 次）") {
		t.Fatalf("retry status = %q", got)
	}
	// A new attempt starting is not success yet.
	tui.onEvent(sweet.Record{Type: "message_start", Message: json.RawMessage(`{"role":"assistant"}`)})
	if hasNoteContaining(tui, "已重试成功") != 0 {
		t.Fatalf("noted retry success before the attempt finished: %v", noteTexts(tui))
	}
	tui.onEvent(sweet.Record{Type: "message_end", Message: json.RawMessage(`{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"ok"}]}`)})
	tui.onEvent(sweet.Record{Type: "auto_retry_end", Success: true, Attempt: 1})
	if hasNoteContaining(tui, "错误：529") != 0 {
		t.Fatalf("recovered retry left an error note: %v", noteTexts(tui))
	}
	if got := hasNoteContaining(tui, "已重试成功（第 1 次）"); got != 1 {
		t.Fatalf("retry success note count = %d: %v", got, noteTexts(tui))
	}
}

func TestRetryExhaustedShowsFinalErrorOnce(t *testing.T) {
	tui := newErrorTui()
	tui.beginTurn("hi")
	tui.onEvent(sweet.Record{Type: "message_end", Message: json.RawMessage(`{"role":"assistant","stopReason":"error","errorMessage":"first failure"}`)})
	tui.onEvent(sweet.Record{Type: "auto_retry_start", Attempt: 1, ErrorMessage: "first failure"})
	tui.onEvent(sweet.Record{Type: "auto_retry_end", Success: false, Attempt: 1, FinalError: "502 bad gateway\nfrom upstream"})
	tui.onEvent(sweet.Record{Type: "agent_settled"})
	if got := hasNoteContaining(tui, "错误：502 bad gateway from upstream"); got != 1 {
		t.Fatalf("final error count = %d: %v", got, noteTexts(tui))
	}
	if hasNoteContaining(tui, "first failure") != 0 {
		t.Fatalf("stale attempt error shown: %v", noteTexts(tui))
	}
	if got := tui.status(); got != "" {
		t.Fatalf("status after settle = %q", got)
	}
}

func TestFatalModelErrorFallbacksAndStops(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  string
		want string
	}{
		{"empty-error", `{"role":"assistant","stopReason":"error"}`, "错误：模型返回错误"},
		{"multiline-long", `{"role":"assistant","stopReason":"error","errorMessage":"line one\nline two ` + strings.Repeat("x", 300) + `"}`, "错误：line one line two"},
		{"empty-stop", `{"role":"assistant","stopReason":"stop","content":[]}`, "模型未返回内容"},
		{"length", `{"role":"assistant","stopReason":"length","content":[{"type":"text","text":"partial"}]}`, "回答达到长度上限，可能不完整"},
		{"unknown", `{"role":"assistant","stopReason":"weird","content":[{"type":"text","text":"partial"}]}`, "模型异常结束：weird"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tui := newErrorTui()
			tui.beginTurn("hi")
			tui.onEvent(sweet.Record{Type: "message_end", Message: json.RawMessage(tc.msg)})
			tui.onEvent(sweet.Record{Type: "agent_settled"})
			if got := hasNoteContaining(tui, tc.want); got != 1 {
				t.Fatalf("note count for %q = %d: %v", tc.want, got, noteTexts(tui))
			}
			if tc.name == "multiline-long" && hasNoteContaining(tui, "（已截断）") != 1 {
				t.Fatalf("long error was not truncated: %v", noteTexts(tui))
			}
		})
	}
}

func TestAbortNoteAndParseExtensionErrors(t *testing.T) {
	tui := newErrorTui()
	tui.beginTurn("hi")
	tui.abort()
	tui.onEvent(sweet.Record{Type: "message_end", Message: json.RawMessage(`{"role":"assistant","stopReason":"aborted"}`)})
	tui.onEvent(sweet.Record{Type: "agent_settled"})
	if got := hasNoteContaining(tui, "已中止"); got != 1 {
		t.Fatalf("abort note count = %d: %v", got, noteTexts(tui))
	}
	if got := tui.status(); got != "" {
		t.Fatalf("status after abort settle = %q", got)
	}
	if hasNoteContaining(tui, "错误：") != 0 {
		t.Fatalf("abort was shown as an error: %v", noteTexts(tui))
	}

	tui.onEvent(sweet.Record{Type: "parse_error"})
	tui.onEvent(sweet.Record{Type: "parse_error"})
	tui.onEvent(sweet.Record{Type: "extension_error", Error: "handler boom"})
	if got := hasNoteContaining(tui, "响应解析失败"); got != 1 {
		t.Fatalf("parse error note count = %d: %v", got, noteTexts(tui))
	}
	if got := hasNoteContaining(tui, "错误：扩展运行失败：handler boom"); got != 1 {
		t.Fatalf("extension error note count = %d: %v", got, noteTexts(tui))
	}
}
