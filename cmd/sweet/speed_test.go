package main

import (
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

func TestFormatTokenSpeedUsesCompactKiloAndChineseSeconds(t *testing.T) {
	for _, tc := range []struct {
		speed float64
		want  string
	}{
		{0, "--"},
		{42.4, "42词元/秒"},
		{999.4, "999词元/秒"},
		{999.6, "1.0K词元/秒"},
		{12345, "12.3K词元/秒"},
		{200000, "200K词元/秒"},
	} {
		if got := formatTokenSpeed(tc.speed); got != tc.want {
			t.Errorf("formatTokenSpeed(%v) = %q, want %q", tc.speed, got, tc.want)
		}
	}
}

func TestSpeedStyleHasFiveBandsAtExactBoundaries(t *testing.T) {
	red := "38;2;229;72;77"
	orange := "38;2;245;158;11"
	green := "38;2;48;164;108"
	cyan := "38;2;14;165;198"
	blue := "38;2;59;130;246"
	for _, tc := range []struct {
		speed float64
		want  string
	}{
		{0, red},
		{49.99, red},
		{50, orange},
		{99.99, orange},
		{100, green},
		{149.99, green},
		{150, cyan},
		{249.99, cyan},
		{250, blue},
		{1000, blue},
	} {
		if got := speedStyle(tc.speed); got != tc.want {
			t.Errorf("speedStyle(%v) = %q, want %q", tc.speed, got, tc.want)
		}
	}
	theme := themeColors{accent: "38;2;169;199;173", success: "38;2;153;189;155", danger: "38;2;213;144;144"}
	for _, speed := range []float64{40, 70, 120, 170, 220, 300} {
		style := speedStyle(speed)
		if got := resolveThemeStyle(style, theme); got != style {
			t.Errorf("Gexi theme overrode speed color for %v: %q -> %q", speed, style, got)
		}
	}
}

func TestLatestSpeedBadgeUsesMostRecentValidRequest(t *testing.T) {
	tui := &tui{stats: sessionStats{speedSamples: []float64{60, 120}}}
	if label, style, ok := tui.speedBadge(); !ok || label != "120词元/秒" || style != speedStyle(120) {
		t.Fatalf("speedBadge = %q/%q/%v, want latest 120词元/秒", label, style, ok)
	}
	tui.stats.speedSamples = []float64{60, 200000}
	if label, style, ok := tui.speedBadge(); !ok || label != "200K词元/秒" || style != speedStyle(200000) {
		t.Fatalf("speedBadge = %q/%q/%v, want latest 200K词元/秒", label, style, ok)
	}
}

func TestFinishLLMStepSkipsAbortedSpeedSample(t *testing.T) {
	base := time.Unix(1000, 0)
	now := base.Add(3 * time.Second)
	tui := &tui{now: func() time.Time { return now }}
	tui.requestStarted = base
	tui.firstTokenAt = base.Add(time.Second)
	tui.finishLLMStep(&sweet.Usage{Output: 100}, true)
	if len(tui.stats.speedSamples) != 1 || tui.stats.speedSamples[0] != 50 {
		t.Fatalf("first sample = %v, want 50 tok/s", tui.stats.speedSamples)
	}
	now = base.Add(5 * time.Second)
	tui.requestStarted = base
	tui.firstTokenAt = base.Add(time.Second)
	tui.finishLLMStep(&sweet.Usage{Output: 100}, false)
	if len(tui.stats.speedSamples) != 1 {
		t.Fatalf("aborted step changed speed samples: %v", tui.stats.speedSamples)
	}
}

func TestMeasuredReplySpeedFollowsMagpieDecodeOf(t *testing.T) {
	ms := time.Millisecond
	// Plain reply: all output over the window from the first token to the end.
	if speed, ok := measuredReplySpeed(40, 0, replyTiming{Total: 5 * time.Second, FirstToken: time.Second}); !ok || speed != 10 {
		t.Fatalf("plain reply = %v, %v; want 10, true", speed, ok)
	}
	// A window under 100ms, or a pace over 10000 tok/s, tells no speed.
	if _, ok := measuredReplySpeed(4, 0, replyTiming{Total: 199 * ms, FirstToken: 100 * ms}); ok {
		t.Fatal("decode window under 100ms should not produce a speed sample")
	}
	if speed, ok := measuredReplySpeed(1, 0, replyTiming{Total: 200 * ms, FirstToken: 100 * ms}); !ok || speed != 10 {
		t.Fatalf("100ms window = %v, %v; want 10, true", speed, ok)
	}
	if _, ok := measuredReplySpeed(1001, 0, replyTiming{Total: 200 * ms, FirstToken: 100 * ms}); ok {
		t.Fatal("speed above 10000 tok/s should be filtered as a burst")
	}
	if speed, ok := measuredReplySpeed(1000, 0, replyTiming{Total: 200 * ms, FirstToken: 100 * ms}); !ok || speed != 10000 {
		t.Fatalf("10000 tok/s window = %v, %v; want 10000, true", speed, ok)
	}
	// A streamed reasoning reply counts all output from its first reasoning token.
	streamed := replyTiming{Total: 4946 * ms, FirstToken: 2659 * ms, FirstReasoning: 2659 * ms, FirstText: 3727 * ms, Flow: 1292 * ms}
	if speed, ok := measuredReplySpeed(378, 141, streamed); !ok || int(speed) != 165 {
		t.Fatalf("streamed reasoning reply = %v, %v; want ~165, true", speed, ok)
	}
	// Reasoning counted but never streamed: the answer alone, from its first text.
	hidden := replyTiming{Total: 4946 * ms, FirstToken: 2659 * ms, FirstText: 3727 * ms, Flow: 1292 * ms}
	if speed, ok := measuredReplySpeed(378, 141, hidden); !ok || int(speed) != 194 {
		t.Fatalf("hidden reasoning reply = %v, %v; want ~194, true", speed, ok)
	}
	// Reasoning counted with no text at all (reasoning plus a tool call): all
	// output from the first token.
	thinkOnly := replyTiming{Total: 3819 * ms, FirstToken: 2263 * ms, FirstReasoning: 2263 * ms, Flow: 1542 * ms}
	if speed, ok := measuredReplySpeed(253, 95, thinkOnly); !ok || int(speed) != 162 {
		t.Fatalf("reasoning-plus-tool-call reply = %v, %v; want ~162, true", speed, ok)
	}
	// More reasoning tokens than output is impossible.
	if _, ok := measuredReplySpeed(100, 150, replyTiming{Total: 5 * time.Second, FirstToken: time.Second, FirstReasoning: time.Second, FirstText: 2 * time.Second}); ok {
		t.Fatal("reasoning above output should not produce a speed")
	}
	// A reply held back and let go in a burst tells no speed: its content
	// flow is under a quarter of the tail after its first answer text.
	if _, ok := measuredReplySpeed(400, 0, replyTiming{Total: 10 * time.Second, FirstToken: 2 * time.Second, FirstText: 2 * time.Second, Flow: time.Second}); ok {
		t.Fatal("held flow (content burst) should not produce a speed")
	}
	// A short window preceded by a wait over four times its length is a burst.
	if _, ok := measuredReplySpeed(40, 0, replyTiming{Total: 6000 * ms, FirstToken: 5600 * ms}); ok {
		t.Fatal("held window (short burst after a long wait) should not produce a speed")
	}
	// Answer written over 20 times faster than the reasoning came before it.
	heldPace := replyTiming{Total: 10736 * ms, FirstToken: 1000 * ms, FirstReasoning: 1000 * ms, FirstText: 10500 * ms}
	if _, ok := measuredReplySpeed(550, 22, heldPace); ok {
		t.Fatal("held pace (answer burst after slow reasoning) should not produce a speed")
	}
	if got, ok := medianSpeed([]float64{15, 10, 20}); !ok || got != 15 {
		t.Fatalf("median of 15,10,20 = %v, %v; want 15", got, ok)
	}
	if got, ok := medianSpeed([]float64{25, 10, 20, 15}); !ok || got != 17.5 {
		t.Fatalf("median of 25,10,20,15 = %v, %v; want 17.5", got, ok)
	}
	if _, ok := medianSpeed(nil); ok {
		t.Fatal("no samples should not report a speed")
	}
}

func TestContentFlowSpreadsTenthToNineTenthsOverWhole(t *testing.T) {
	base := time.Unix(1000, 0)
	at := func(d time.Duration) time.Time { return base.Add(d) }
	if got := contentFlow(nil); got != 0 {
		t.Fatalf("contentFlow(nil) = %v, want 0", got)
	}
	marks := []streamMark{
		{at: at(0), length: 10},
		{at: at(100 * time.Millisecond), length: 50},
		{at: at(200 * time.Millisecond), length: 100},
	}
	if got := contentFlow(marks); got != 250*time.Millisecond {
		t.Fatalf("contentFlow(10%%@0, 50%%@100ms, 100%%@200ms) = %v, want 250ms", got)
	}
	burst := []streamMark{{at: at(0), length: 100}, {at: at(0), length: 200}}
	if got := contentFlow(burst); got != 0 {
		t.Fatalf("contentFlow(single-tick burst) = %v, want 0 (flow unknown)", got)
	}
}

func TestFinishLLMStepUsesReasoningAwareTiming(t *testing.T) {
	base := time.Unix(1000, 0)
	now := base.Add(4946 * time.Millisecond)
	r := 141
	tui := &tui{now: func() time.Time { return now }}
	tui.requestStarted = base
	tui.firstTokenAt = base.Add(2659 * time.Millisecond)
	tui.firstReasoningAt = base.Add(2659 * time.Millisecond)
	tui.firstTextAt = base.Add(3727 * time.Millisecond)
	tui.finishLLMStep(&sweet.Usage{Output: 378, Reasoning: &r}, true)
	if len(tui.stats.speedSamples) != 1 || int(tui.stats.speedSamples[0]) != 165 {
		t.Fatalf("speed samples = %v, want one ~165 sample", tui.stats.speedSamples)
	}
	if !tui.firstTokenAt.IsZero() || !tui.firstReasoningAt.IsZero() || !tui.firstTextAt.IsZero() || len(tui.streamMarks) != 0 || tui.streamBytes != 0 {
		t.Fatalf("reply timing not cleared after the step: firstToken=%v firstReasoning=%v firstText=%v marks=%d bytes=%d", tui.firstTokenAt, tui.firstReasoningAt, tui.firstTextAt, len(tui.streamMarks), tui.streamBytes)
	}
}

func TestBottomBorderShowsPercentageAndColoredSpeedWithoutContextWord(t *testing.T) {
	tui := &tui{
		width: 100, height: 24, model: "m",
		contextWindow: 128000, contextTokens: 32000, contextKnown: true,
		stats: sessionStats{speedSamples: []float64{200000}},
	}
	frame := tui.frame()
	bottom := boxRows(frame)[tui.height]
	if !strings.Contains(bottom, "25% · 200K词元/秒") {
		t.Fatalf("bottom border = %q, want 25%% · 200K词元/秒", bottom)
	}
	if strings.Contains(bottom, "Context") {
		t.Fatalf("bottom border should not contain Context word: %q", bottom)
	}
	// The median of 40, 200000 and 60 is 60 tok/s: orange, with the speed
	// color kept fixed even when a Gexi palette is active.
	tui.stats.speedSamples = []float64{40, 200000, 60}
	if label, style, ok := tui.speedBadge(); !ok || label != "60词元/秒" || style != speedStyle(60) {
		t.Fatalf("speedBadge = %q/%q/%v, want 60词元/秒 orange", label, style, ok)
	}
	tui.width = 100
	tui.theme = themeColors{accent: "38;2;169;199;173", success: "38;2;153;189;155", warning: "38;2;211;187;139", danger: "38;2;213;144;144"}
	frame = tui.frame()
	if !strings.Contains(frame, "["+speedStyle(60)+"m60词元/秒[0m") {
		t.Fatalf("frame lost fixed speed color under Gexi theme: %q", frame)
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
				t.Fatalf("width %d row %d overflows: %d cells", w, row, used)
			}
		}
	}
}
