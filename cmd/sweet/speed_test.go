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
		{42.4, "42/秒"},
		{999.4, "999/秒"},
		{999.6, "1.0K/秒"},
		{12345, "12.3K/秒"},
		{200000, "200K/秒"},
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
	if label, style, ok := tui.speedBadge(); !ok || label != "120/秒" || style != speedStyle(120) {
		t.Fatalf("speedBadge = %q/%q/%v, want latest 120/秒", label, style, ok)
	}
	tui.stats.speedSamples = []float64{60, 200000}
	if label, style, ok := tui.speedBadge(); !ok || label != "200K/秒" || style != speedStyle(200000) {
		t.Fatalf("speedBadge = %q/%q/%v, want latest 200K/秒", label, style, ok)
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

func TestMeasuredReplySpeedFiltersAndMedian(t *testing.T) {
	if speed, ok := measuredReplySpeed(40, 4*time.Second); !ok || speed != 10 {
		t.Fatalf("measuredReplySpeed(40, 4s) = %v, %v; want 10, true", speed, ok)
	}
	if _, ok := measuredReplySpeed(4, 99*time.Millisecond); ok {
		t.Fatal("decode window under 100ms should not produce a speed sample")
	}
	if speed, ok := measuredReplySpeed(1, 100*time.Millisecond); !ok || speed != 10 {
		t.Fatalf("measuredReplySpeed(1, 100ms) = %v, %v; want 10, true", speed, ok)
	}
	if _, ok := measuredReplySpeed(1001, 100*time.Millisecond); ok {
		t.Fatal("speed above 10000 tok/s should be filtered as a burst")
	}
	if speed, ok := measuredReplySpeed(1000, 100*time.Millisecond); !ok || speed != 10000 {
		t.Fatalf("measuredReplySpeed(1000, 100ms) = %v, %v; want 10000, true", speed, ok)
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

func TestBottomBorderShowsPercentageAndColoredSpeedWithoutContextWord(t *testing.T) {
	tui := &tui{
		width: 100, height: 24, model: "m",
		contextWindow: 128000, contextTokens: 32000, contextKnown: true,
		stats: sessionStats{speedSamples: []float64{200000}},
	}
	frame := tui.frame()
	bottom := boxRows(frame)[tui.height]
	if !strings.Contains(bottom, "25% · 200K/秒") {
		t.Fatalf("bottom border = %q, want 25%% · 200K/秒", bottom)
	}
	if strings.Contains(bottom, "Context") {
		t.Fatalf("bottom border should not contain Context word: %q", bottom)
	}
	// The median of 40, 200000 and 60 is 60 tok/s: orange, with the speed
	// color kept fixed even when a Gexi palette is active.
	tui.stats.speedSamples = []float64{40, 200000, 60}
	if label, style, ok := tui.speedBadge(); !ok || label != "60/秒" || style != speedStyle(60) {
		t.Fatalf("speedBadge = %q/%q/%v, want 60/秒 orange", label, style, ok)
	}
	tui.width = 100
	tui.theme = themeColors{accent: "38;2;169;199;173", success: "38;2;153;189;155", warning: "38;2;211;187;139", danger: "38;2;213;144;144"}
	frame = tui.frame()
	if !strings.Contains(frame, "["+speedStyle(60)+"m60/秒[0m") {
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
