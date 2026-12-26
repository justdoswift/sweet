package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func framePlainText(tui *tui) string {
	f := tui.buildFrame()
	if f == nil {
		return ""
	}
	var sb strings.Builder
	for row := 1; row <= f.height && row < len(f.screen); row++ {
		for _, sp := range f.screen[row] {
			sb.WriteString(sp.Text)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func historyMessages(t *testing.T, count int, width int, marker string) []json.RawMessage {
	t.Helper()
	var msgs []json.RawMessage
	for i := 0; i < count; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		prefix := ""
		if i == 0 {
			prefix = marker + " "
		}
		line := prefix + strings.Repeat("words ", width)
		payload := map[string]any{"role": role, "content": line}
		if role == "assistant" {
			payload["stopReason"] = "stop"
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		msgs = append(msgs, raw)
	}
	return msgs
}

func TestTranscriptSpillReadsBackForScrollback(t *testing.T) {
	oldBudget := transcriptSpillBudget
	transcriptSpillBudget = 2048
	defer func() { transcriptSpillBudget = oldBudget }()

	tui := &tui{width: 90, height: 20, model: "m"}
	defer tui.resetTranscriptMemory()
	msgs := historyMessages(t, 30, 120, "OLDEST-MARKER") // each item is well above the min spill size
	tui.restoreHistory(msgs)

	if tui.spillFile == nil {
		t.Fatal("restoring a session over budget should create a spill file")
	}
	spilled := 0
	for i := range tui.items {
		it := &tui.items[i]
		if !it.spilled {
			continue
		}
		spilled++
		if it.text != "" {
			t.Fatalf("spilled item %d still keeps text in memory", i)
		}
	}
	if spilled == 0 {
		t.Fatal("no items were spilled over budget")
	}
	if got := tui.itemText(&tui.items[0]); !strings.Contains(got, "OLDEST-MARKER") {
		t.Fatalf("spilled first item text = %q, want marker", got)
	}

	// Render the bottom, then scroll all the way to the top: the spilled
	// earliest message must come back unchanged.
	framePlainText(tui)
	tui.scroll = tui.scrollTotal
	top := framePlainText(tui)
	if !strings.Contains(top, "OLDEST-MARKER") {
		t.Fatalf("scrolled-back top frame missing spilled text:\n%s", top)
	}

	// Width changes force re-rendering from the spill file as well.
	tui.width = 60
	tui.scroll = tui.scrollTotal
	narrow := framePlainText(tui)
	if !strings.Contains(narrow, "OLDEST-MARKER") {
		t.Fatalf("narrow top frame missing spilled text:\n%s", narrow)
	}
}

func TestFrameKeepsRenderedLinesOnlyNearViewport(t *testing.T) {
	oldLineBudget := transcriptLineCacheBudget
	transcriptLineCacheBudget = 1
	defer func() { transcriptLineCacheBudget = oldLineBudget }()
	tui := &tui{width: 90, height: 20, model: "m"}
	msgs := historyMessages(t, 40, 80, "TOP-ITEM")
	tui.restoreHistory(msgs)
	if len(tui.items) != 40 {
		t.Fatalf("items = %d, want 40", len(tui.items))
	}

	bottom := framePlainText(tui)
	if !strings.Contains(bottom, "words") {
		t.Fatalf("bottom frame rendered nothing:\n%s", bottom)
	}
	if tui.items[0].lines != nil {
		t.Fatal("far off-screen first item should not keep rendered lines")
	}
	if !tui.items[0].hDone {
		t.Fatal("off-screen first item should keep its height cache")
	}
	last := len(tui.items) - 1
	if tui.items[last].lines == nil {
		t.Fatal("visible last item should keep rendered lines")
	}

	tui.scroll = tui.scrollTotal
	top := framePlainText(tui)
	if !strings.Contains(top, "TOP-ITEM") {
		t.Fatalf("scrolled top frame missing first item:\n%s", top)
	}
	if tui.items[0].lines == nil {
		t.Fatal("visible first item after scrolling up should cache rendered lines")
	}
	if tui.items[last].lines != nil {
		t.Fatal("off-screen last item should release rendered lines")
	}
}

func TestStreamingAppendUsesBuilderAndKeepsText(t *testing.T) {
	tui := &tui{width: 80, height: 20, model: "m", streamIdx: -1, thinkIdx: -1}
	for i := 0; i < 2000; i++ {
		tui.appendDelta("abc")
	}
	if len(tui.items) != 1 {
		t.Fatalf("items = %d, want 1", len(tui.items))
	}
	if got := tui.items[0].text; got != strings.Repeat("abc", 2000) {
		t.Fatalf("streamed text length/content mismatch: %d", len(got))
	}
	if tui.items[0].textBuf == nil {
		t.Fatal("streaming item should keep its builder while active")
	}

	tui.appendThinking("think ")
	tui.appendThinking("more")
	if tui.thinkText != "think more" {
		t.Fatalf("thinkText = %q, want builder accumulation", tui.thinkText)
	}
}
