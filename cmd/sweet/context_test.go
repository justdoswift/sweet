package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/justdoswift/sweet/sweet"
)

func contextHistoryMessage(t *testing.T, usage map[string]any, stopReason string) json.RawMessage {
	t.Helper()
	msg, err := json.Marshal(map[string]any{
		"role":       "assistant",
		"content":    []map[string]any{{"type": "text", "text": "Hello"}},
		"stopReason": stopReason,
		"usage":      usage,
	})
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

func TestContextBadgeOnBottomBorder(t *testing.T) {
	tui := &tui{width: 100, height: 24, model: "m", contextWindow: 128000, contextTokens: 32000, contextKnown: true}
	rows := boxRows(tui.frame())
	got := strings.TrimLeft(rows[tui.height], " ")
	if !strings.Contains(got, "25% · --") || strings.Contains(got, "Context") || !strings.HasPrefix(got, "╰") || !strings.HasSuffix(got, "─╯") {
		t.Fatalf("bottom border = %q, want 25%% and speed placeholder without Context word", got)
	}
	if strings.Contains(rows[tui.height-1], "25%") {
		t.Fatalf("context label leaked out of the input border:\n%s", allRows(rows, tui.height))
	}

	for _, w := range []int{24, 32, 40, 60, 100} {
		tui.width = w
		frame := tui.frame()
		for row, parts := range frameSegments(frame) {
			used := 0
			for _, s := range parts {
				used += sweet.DisplayWidth(s)
			}
			if used > w {
				t.Errorf("width %d row %d overflows: %d cells", w, row, used)
			}
		}
		got := boxRows(frame)[tui.height]
		if !strings.Contains(got, "25%") || strings.Contains(got, "Context") || !strings.HasSuffix(got, "─╯") {
			t.Errorf("width %d bottom border = %q, want 25%% inside the border without Context word", w, got)
		}
	}
}

func TestContextBadgeFormatting(t *testing.T) {
	for _, tc := range []struct {
		tokens, window int
		known          bool
		label, style   string
		ok             bool
	}{
		{0, 0, false, "", "", false},
		{32000, 128000, false, "--", "2", true},
		{0, 128000, true, "0%", "", true},
		{32000, 128000, true, "25%", "", true},
		{89600, 128000, true, "70%", "@warning", true},
		{115200, 128000, true, "90%", "31", true},
	} {
		tui := &tui{contextTokens: tc.tokens, contextWindow: tc.window, contextKnown: tc.known}
		label, style, ok := tui.contextBadge()
		if label != tc.label || style != tc.style || ok != tc.ok {
			t.Errorf("contextBadge(tokens=%d window=%d known=%v) = %q, %q, %v; want %q, %q, %v", tc.tokens, tc.window, tc.known, label, style, ok, tc.label, tc.style, tc.ok)
		}
	}
}

func TestContextTracksUsageAndCompaction(t *testing.T) {
	tui := &tui{width: 100, height: 24, model: "m", contextWindow: 128000}
	tui.onEvent(sweet.Record{Type: "message_end", Message: contextHistoryMessage(t, map[string]any{
		"input": 50000, "output": 14000, "totalTokens": 64000,
	}, "stop")})
	if got := boxRows(tui.frame())[tui.height]; !strings.Contains(got, "50% · --") || strings.Contains(got, "Context") {
		t.Fatalf("message_end bottom border = %q, want 50%% · --", got)
	}

	tui.onEvent(sweet.Record{Type: "message_end", Message: contextHistoryMessage(t, map[string]any{
		"input": 90000, "output": 10000, "totalTokens": 100000,
	}, "aborted")})
	if got := boxRows(tui.frame())[tui.height]; !strings.Contains(got, "50% · --") {
		t.Fatalf("aborted usage replaced context: bottom border = %q, want 50%% · --", got)
	}

	tui.onEvent(sweet.Record{Type: "message_end", Message: contextHistoryMessage(t, map[string]any{
		"input": 20000, "output": 12000, "cacheRead": 0, "cacheWrite": 0,
	}, "stop")})
	if got := boxRows(tui.frame())[tui.height]; !strings.Contains(got, "25% · --") {
		t.Fatalf("component usage fallback bottom border = %q, want 25%% · --", got)
	}

	tui.onEvent(sweet.Record{Type: "compaction_start"})
	if got := boxRows(tui.frame())[tui.height]; !strings.Contains(got, "Compacting…") || strings.Contains(got, "Context") || strings.Contains(got, "25%") {
		t.Fatalf("compaction_start bottom border = %q, want only Compacting… loading", got)
	}
	tui.onEvent(sweet.Record{Type: "compaction_end"})
	if got := boxRows(tui.frame())[tui.height]; !strings.Contains(got, "-- · --") || strings.Contains(got, "Context") {
		t.Fatalf("compaction_end bottom border = %q, want -- · --", got)
	}
}

func TestContextRestoresFromHistory(t *testing.T) {
	tui := &tui{width: 100, height: 24, model: "m", contextWindow: 128000}
	tui.restoreHistory([]json.RawMessage{
		contextHistoryMessage(t, map[string]any{"input": 40000, "output": 10000, "totalTokens": 50000}, "stop"),
		contextHistoryMessage(t, map[string]any{"input": 80000, "output": 20000, "totalTokens": 100000}, "error"),
	})
	if got := boxRows(tui.frame())[tui.height]; !strings.Contains(got, "39% · --") || strings.Contains(got, "Context") {
		t.Fatalf("restored bottom border = %q, want 39%% · -- from the last valid usage", got)
	}
}
