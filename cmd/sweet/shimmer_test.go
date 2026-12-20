package main

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

func TestShimmerAnimatesOnlyThinkingAndStreamingLabels(t *testing.T) {
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	now := base
	view := &tui{
		width: 80, height: 20, model: "m", busy: true,
		thinkStarted: base, now: func() time.Time { return now },
	}
	if !view.shimmerActive() {
		t.Fatal("思考中 should enable the shimmer")
	}
	spans := view.footerStatusSpans(view.status())
	if len(spans) < 4 {
		t.Fatalf("thinking spans = %+v", spans)
	}
	for i, r := range []rune("思考中") {
		if spans[i].Text != string(r) || !strings.HasPrefix(spans[i].Style, "38;2;") {
			t.Fatalf("shimmer span %d = %+v, want per-rune truecolor", i, spans[i])
		}
	}
	if spans[3].Style != "2" || !strings.Contains(spans[3].Text, "0s") {
		t.Fatalf("elapsed span = %+v, want dim timer", spans[3])
	}
	first := []sweet.Span{spans[0], spans[1], spans[2]}
	now = base.Add(400 * time.Millisecond)
	next := view.footerStatusSpans(view.status())
	if first[0].Style == next[0].Style && first[1].Style == next[1].Style && first[2].Style == next[2].Style {
		t.Fatal("shimmer colors did not move over time")
	}

	view.streaming = true
	if view.status() != "生成中 · 0s" || !view.shimmerActive() {
		t.Fatalf("streaming status = %q active=%v", view.status(), view.shimmerActive())
	}
	stream := view.footerStatusSpans(view.status())
	for i, r := range []rune("生成中") {
		if stream[i].Text != string(r) || !strings.HasPrefix(stream[i].Style, "38;2;") {
			t.Fatalf("stream shimmer span %d = %+v", i, stream[i])
		}
	}

	view.streaming = false
	view.items = []item{{kind: itemToolGroup, tools: []toolCall{{name: "bash", running: true}}}}
	if view.shimmerActive() {
		t.Fatalf("tool-running status %q must not shimmer", view.status())
	}
	for _, sp := range view.footerStatusSpans(view.status()) {
		if strings.Contains(sp.Style, "38;2;") {
			t.Fatalf("tool-running span shimmered: %+v", sp)
		}
	}

	view.statusOverride = "正在中止"
	if view.shimmerActive() {
		t.Fatal("status override must not shimmer")
	}
}

func TestShimmerChangesFrameWithoutChangingVisibleText(t *testing.T) {
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	now := base
	view := &tui{
		width: 80, height: 20, model: "m", busy: true,
		thinkStarted: base, now: func() time.Time { return now },
	}
	first := view.frame()
	now = base.Add(400 * time.Millisecond)
	second := view.frame()
	if first == second {
		t.Fatal("frame did not repaint for shimmer")
	}
	if stripANSI(first) != stripANSI(second) {
		t.Fatal("shimmer changed visible text")
	}
	if !strings.Contains(first, "38;2;") || !strings.Contains(second, "38;2;") {
		t.Fatal("shimmer frame is missing truecolor spans")
	}
}

func TestInputHasNoPromptMarkerAndCursorAligns(t *testing.T) {
	view := &tui{width: 80, height: 20, model: "m", input: []rune("hello"), cursor: 0}
	rows := frameSegments(view.frame())
	input := strings.Join(rows[view.height-1], "")
	if !strings.Contains(input, "│ hello") || strings.Contains(input, "›") {
		t.Fatalf("input row = %q, want no prompt marker", input)
	}
	frame := view.frame()
	matches := cursorMovePattern.FindAllStringSubmatch(frame, -1)
	last := matches[len(matches)-1]
	row, _ := strconv.Atoi(last[1])
	col, _ := strconv.Atoi(last[2])
	if row != view.height-1 || col != 5 {
		t.Fatalf("cursor at start = (%d,%d), want (19,5)", row, col)
	}
	view.cursor = len(view.input)
	frame = view.frame()
	matches = cursorMovePattern.FindAllStringSubmatch(frame, -1)
	last = matches[len(matches)-1]
	row, _ = strconv.Atoi(last[1])
	col, _ = strconv.Atoi(last[2])
	if row != view.height-1 || col != 10 {
		t.Fatalf("cursor at end = (%d,%d), want (19,10)", row, col)
	}
}
