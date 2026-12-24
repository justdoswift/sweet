package main

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

func TestShimmerAnimatesEveryFooterStatusLabel(t *testing.T) {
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
	if spans[3].Style != "2" || !strings.Contains(spans[3].Text, "0秒") {
		t.Fatalf("elapsed span = %+v, want dim timer", spans[3])
	}
	first := []sweet.Span{spans[0], spans[1], spans[2]}
	now = base.Add(400 * time.Millisecond)
	next := view.footerStatusSpans(view.status())
	if first[0].Style == next[0].Style && first[1].Style == next[1].Style && first[2].Style == next[2].Style {
		t.Fatal("shimmer colors did not move over time")
	}

	view.streaming = true
	if view.status() != "生成中 · 0秒" || !view.shimmerActive() {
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
	if got := view.status(); got != "正在运行 bash · 0秒" {
		t.Fatalf("tool-running status = %q", got)
	}
	if !view.shimmerActive() {
		t.Fatalf("tool-running status %q should shimmer", view.status())
	}
	run := view.footerStatusSpans(view.status())
	label := "正在运行 bash"
	if len(run) != len([]rune(label))+1 {
		t.Fatalf("running spans = %+v, want per-rune label plus elapsed", run)
	}
	for i, r := range []rune(label) {
		if run[i].Text != string(r) || !strings.HasPrefix(run[i].Style, "38;2;") {
			t.Fatalf("running shimmer span %d = %+v, want per-rune truecolor", i, run[i])
		}
	}
	if last := run[len(run)-1]; last.Style != "2" || !strings.Contains(last.Text, "0秒") {
		t.Fatalf("running elapsed span = %+v, want dim timer", last)
	}
	firstRun := append([]sweet.Span(nil), run...)
	now = now.Add(400 * time.Millisecond)
	nextRun := view.footerStatusSpans(view.status())
	if firstRun[0].Style == nextRun[0].Style && firstRun[1].Style == nextRun[1].Style && firstRun[2].Style == nextRun[2].Style {
		t.Fatal("running shimcolors did not move over time")
	}

	// A count of tools and the bare label share the same phase.
	view.items = []item{{kind: itemToolGroup, tools: []toolCall{{name: "bash", running: true}, {name: "read", running: true}}}}
	if got := view.status(); got != "正在运行 2 个工具 · 0秒" || !view.shimmerActive() {
		t.Fatalf("multi-tool status = %q active=%v", got, view.shimmerActive())
	}
	if sp := view.footerStatusSpans("正在运行工具"); len(sp) == 0 || !strings.HasPrefix(sp[0].Style, "38;2;") {
		t.Fatalf("bare running label spans = %+v", sp)
	}

	// Every non-empty status label at the footer shimmers, including labels
	// that do not exist yet: there is no allowlist to extend when one is
	// added later.
	for _, label := range []string{"子代理", "子代理 sweet-worker", "子代理 2 个", "正在中止", "已复制", "复制失败", "正在运行工具", "等待你的批准", "压缩上下文"} {
		sp := view.footerStatusSpans(label + " · 3秒")
		runes := []rune(label)
		if len(sp) != len(runes)+1 {
			t.Fatalf("%q spans = %+v, want per-rune label plus elapsed", label, sp)
		}
		for i, r := range runes {
			if sp[i].Text != string(r) || !strings.HasPrefix(sp[i].Style, "38;2;") {
				t.Fatalf("%q shimmer span %d = %+v, want per-rune truecolor", label, i, sp[i])
			}
		}
		if last := sp[len(sp)-1]; last.Style != "2" || !strings.Contains(last.Text, "3秒") {
			t.Fatalf("%q elapsed span = %+v, want dim timer", label, last)
		}
	}

	for _, override := range []string{"正在中止", "已复制", "复制失败", "后台同步中"} {
		view.statusOverride = override
		if !view.shimmerActive() {
			t.Fatalf("status override %q should shimmer", override)
		}
		for _, sp := range view.footerStatusSpans(view.status()) {
			if !strings.HasPrefix(sp.Style, "38;2;") {
				t.Fatalf("override %q span did not shimmer: %+v", override, sp)
			}
		}
	}

	// Idle with nothing to say has no footer label and must not animate.
	view.statusOverride = ""
	view.busy = false
	view.items = nil
	if view.shimmerActive() {
		t.Fatal("idle footer must not shimmer")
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
	// The loading spinner under the transcript advances its glyph on this
	// same clock, so normalise that one row and require every other visible
	// character to stay put.
	if stripSpinnerFrames(stripANSI(first)) != stripSpinnerFrames(stripANSI(second)) {
		t.Fatal("shimmer changed visible text")
	}
	if !strings.Contains(first, "38;2;") || !strings.Contains(second, "38;2;") {
		t.Fatal("shimmer frame is missing truecolor spans")
	}
}

// TestShimmerFollowsGexiThemeAccent checks the highlight peak is the exact
// accent Gexi sent, and the resting colour stays in that accent's hue rather
// than the old fixed blue pair.
func TestShimmerFollowsGexiThemeAccent(t *testing.T) {
	tc := themeColors{accent: truecolorSGR("#4fe3c1")}
	base, peak := shimmerPalette(tc)
	wantPeak := [3]float64{79, 227, 193}
	if peak != wantPeak {
		t.Fatalf("shimmer peak = %v, want theme accent %v", peak, wantPeak)
	}
	for i := range base {
		want := 128 + (wantPeak[i]-128)*shimmerAccentShare
		if math.Abs(base[i]-want) > 1e-9 {
			t.Errorf("base[%d] = %v, want %v", i, base[i], want)
		}
	}
	if base == shimmerFallbackBase {
		t.Fatal("themed shimmer kept the fixed blue-slate base")
	}

	// At phase 0.2 on a three-rune label the sweep centre sits exactly on
	// the first rune, so its ramp reaches full accent strength.
	view := &tui{theme: tc}
	at := time.UnixMilli(320) // 320 / 1600 = 0.2
	spans := view.shimmerSpans("生成中", at)
	if len(spans) != 3 || spans[0].Style != "38;2;79;227;193" {
		t.Fatalf("themed shimmer spans = %+v, want first rune at accent %s", spans, tc.accent)
	}
	for _, sp := range spans {
		if !strings.HasPrefix(sp.Style, "38;2;") {
			t.Errorf("themed shimmer span %+v is not truecolor", sp)
		}
	}

	other := &tui{theme: themeColors{accent: truecolorSGR("#d59090")}}
	if got := other.shimmerSpans("生成中", at)[0].Style; got != "38;2;213;144;144" {
		t.Fatalf("changed theme shimmer = %q, want new accent 213;144;144", got)
	}
}

// TestShimmerAccentStaysVisibleOnBlueThemes guards the resting color from
// becoming saturated blue itself: a blue accent must still sweep from a muted
// slate-gray label to a bright accent highlight.
func TestShimmerAccentStaysVisibleOnBlueThemes(t *testing.T) {
	for _, hex := range []string{"#007aff", "#2563eb"} {
		base, peak := shimmerPalette(themeColors{accent: truecolorSGR(hex)})
		baseRange := max(base[0], max(base[1], base[2])) - min(base[0], min(base[1], base[2]))
		peakRange := max(peak[0], max(peak[1], peak[2])) - min(peak[0], min(peak[1], peak[2]))
		if baseRange > peakRange*0.35 {
			t.Errorf("%s base = %v is too saturated; peak = %v", hex, base, peak)
		}
		for i := range base {
			if base[i] < 90 || base[i] > 165 {
				t.Errorf("%s base[%d] = %.1f, want a mid gray visible on light and dark backgrounds", hex, i, base[i])
			}
		}
	}
}

// TestShimmerWithoutThemeKeepsFallback checks standalone Sweet, and a
// malformed accent, still have a visible slate-to-blue sweep.
func TestShimmerWithoutThemeKeepsFallback(t *testing.T) {
	for _, tc := range []themeColors{{}, {accent: "36"}, {accent: "38;2;bad;0;0"}} {
		base, peak := shimmerPalette(tc)
		if base != shimmerFallbackBase || peak != shimmerFallbackPeak {
			t.Errorf("fallback palette for %+v = %v/%v, want %v/%v", tc, base, peak, shimmerFallbackBase, shimmerFallbackPeak)
		}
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

// stripSpinnerFrames removes the rotating loading glyph so a frame comparison
// can focus on every other visible character.
func stripSpinnerFrames(s string) string {
	for _, r := range thinkingSpinnerFrames {
		s = strings.ReplaceAll(s, string(r), " ")
	}
	return s
}
