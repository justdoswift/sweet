package main

import (
	"strings"
	"testing"
	"time"
)

func TestTurnLoadingSitsLeftUnderLatestContentForWholeTurn(t *testing.T) {
	base := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	tui := &tui{
		width: 100, height: 20, model: "m", busy: true, streaming: true,
		thinkStarted: base, now: func() time.Time { return base },
		items: []item{{kind: itemAssistant, text: "第一行正文\n第二行正文"}},
	}
	spinner := string(turnLoadingFrames[0])
	isSpinnerRow := func(row string) bool {
		trimmed := strings.TrimSpace(row)
		for _, f := range turnLoadingFrames {
			if trimmed == string(f) {
				return true
			}
		}
		return false
	}
	checkShown := func(label string) {
		t.Helper()
		rows := boxRows(tui.frame())
		contentRow, spinnerRow, bottomRow := -1, -1, tui.height
		for r := 1; r < tui.height; r++ {
			if strings.Contains(rows[r], "第二行正文") {
				contentRow = r
			}
			if isSpinnerRow(rows[r]) {
				spinnerRow = r
			}
		}
		if contentRow < 0 || spinnerRow != contentRow+1 {
			t.Fatalf("%s: spinner row = %d, content row = %d\n%v", label, spinnerRow, contentRow, rows)
		}
		contentIndent := len(rows[contentRow]) - len(strings.TrimLeft(rows[contentRow], " "))
		spinnerIndent := len(rows[spinnerRow]) - len(strings.TrimLeft(rows[spinnerRow], " "))
		if contentIndent != spinnerIndent {
			t.Fatalf("%s: spinner not left-aligned with content: content=%q spinner=%q", label, rows[contentRow], rows[spinnerRow])
		}
		if strings.Contains(rows[bottomRow], "正在输出") || isSpinnerRow(rows[bottomRow]) {
			t.Fatalf("%s: loading should not be on the input box: %q", label, rows[bottomRow])
		}
	}
	checkShown("streaming text")

	// Thinking / waiting for the model / running tools are all part of the turn.
	tui.streaming = false
	tui.items = []item{{kind: itemThinking}, {kind: itemToolGroup, tools: []toolCall{{name: "bash", running: true}}}}
	tui.items = []item{{kind: itemAssistant, text: "第一行正文\n第二行正文"}}
	checkShown("non-text phase")

	next := base.Add(turnLoadingInterval)
	tui.now = func() time.Time { return next }
	wantFrame := turnLoadingFrames[int(next.UnixMilli()/turnLoadingInterval.Milliseconds())%len(turnLoadingFrames)]
	if got := tui.turnLoadingLine(); got[0].Text != string(wantFrame) {
		t.Fatalf("next loading frame = %q, want %q", got[0].Text, wantFrame)
	}

	tui.busy = false
	tui.thinkStarted = time.Time{}
	if got := tui.turnLoadingLine(); got != nil {
		t.Fatalf("loading survived turn end: %+v", got)
	}
	rows := boxRows(tui.frame())
	for r := 1; r <= tui.height; r++ {
		if isSpinnerRow(rows[r]) || strings.Contains(rows[r], "正在输出") {
			t.Fatalf("loading remained after turn end: row %d %q", r, rows[r])
		}
	}
	_ = spinner
}
