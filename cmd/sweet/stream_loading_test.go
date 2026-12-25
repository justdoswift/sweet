package main

import (
	"strings"
	"testing"
	"time"
)

func TestStreamingLoadingSitsLeftUnderLatestContent(t *testing.T) {
	base := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	tui := &tui{
		width: 100, height: 20, model: "m", busy: true, streaming: true,
		thinkStarted: base, now: func() time.Time { return base },
		items: []item{{kind: itemAssistant, text: "第一行正文\n第二行正文"}},
	}
	rows := boxRows(tui.frame())
	contentRow, spinnerRow, bottomRow := -1, -1, tui.height
	spinner := string(streamingLoadingFrames[0])
	for r := 1; r < tui.height; r++ {
		if strings.Contains(rows[r], "第二行正文") {
			contentRow = r
		}
		if strings.Contains(rows[r], spinner) {
			spinnerRow = r
		}
	}
	if contentRow < 0 || spinnerRow != contentRow+1 {
		t.Fatalf("spinner row = %d, content row = %d\n%v", spinnerRow, contentRow, rows)
	}
	contentIndent := len(rows[contentRow]) - len(strings.TrimLeft(rows[contentRow], " "))
	spinnerIndent := len(rows[spinnerRow]) - len(strings.TrimLeft(rows[spinnerRow], " "))
	if contentIndent != spinnerIndent {
		t.Fatalf("spinner not left-aligned with content: content=%q spinner=%q", rows[contentRow], rows[spinnerRow])
	}
	if strings.Contains(rows[bottomRow], "正在输出") || strings.Contains(rows[bottomRow], spinner) {
		t.Fatalf("loading should not be on the input box: %q", rows[bottomRow])
	}
	if got := tui.streamingLoadingLine(); got[0].Text != spinner {
		t.Fatalf("loading frame = %q, want %q", got[0].Text, spinner)
	}
	tui.now = func() time.Time { return base.Add(80 * time.Millisecond) }
	if got := tui.streamingLoadingLine(); got[0].Text != string(streamingLoadingFrames[1]) {
		t.Fatalf("next loading frame = %q", got[0].Text)
	}
	tui.streaming = false
	if code := strings.Join(func() []string {
		var a []string
		for r := 1; r <= tui.height; r++ {
			a = append(a, boxRows(tui.frame())[r])
		}
		return a
	}(), "\n"); strings.Contains(code, spinner) || strings.Contains(code, "正在输出") {
		t.Fatalf("loading remained after streaming stopped: %q", code)
	}
}
