package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

const shimmerPeriod = 1600 * time.Millisecond

// 80ms keeps the sweep smooth without redrawing while Sweet is idle.
const shimmerFrameInterval = 80 * time.Millisecond

// A blue-slate sweep stays readable on both light and dark terminals.
var (
	shimmerBase = [3]float64{122, 132, 148}
	shimmerPeak = [3]float64{0, 122, 255}
)

func shimmerLabel(status string) string {
	main := status
	if i := strings.Index(status, " · "); i >= 0 {
		main = status[:i]
	}
	return main
}

// shimmerActive reports whether the footer has a status label to animate.
// Every non-empty label at that position shimmers, including overrides such
// as 正在中止 or 已复制, so no status is left static beside the others.
func (t *tui) shimmerActive() bool {
	return shimmerLabel(t.status()) != ""
}

func shimmerPhase(at time.Time) float64 {
	period := shimmerPeriod.Milliseconds()
	p := at.UnixMilli() % period
	if p < 0 {
		p += period
	}
	return float64(p) / float64(period)
}

// shimmerSpans paints a soft highlight that sweeps left to right across the
// phase label. Every rune carries an explicit truecolor style so the wave is
// independent of the terminal's default foreground and Gexi theme overrides.
func (t *tui) shimmerSpans(label string, at time.Time) []sweet.Span {
	runes := []rune(label)
	if len(runes) == 0 {
		return nil
	}
	center := -1 + shimmerPhase(at)*float64(len(runes)+2)
	const sigma = 0.55
	spans := make([]sweet.Span, 0, len(runes))
	for i, r := range runes {
		d := float64(i) - center
		intensity := math.Exp(-(d * d) / (2 * sigma * sigma))
		if intensity > 1 {
			intensity = 1
		}
		red := int(math.Round(shimmerBase[0] + (shimmerPeak[0]-shimmerBase[0])*intensity))
		green := int(math.Round(shimmerBase[1] + (shimmerPeak[1]-shimmerBase[1])*intensity))
		blue := int(math.Round(shimmerBase[2] + (shimmerPeak[2]-shimmerBase[2])*intensity))
		spans = append(spans, sweet.Span{
			Text:  string(r),
			Style: fmt.Sprintf("38;2;%d;%d;%d", red, green, blue),
		})
	}
	return spans
}
