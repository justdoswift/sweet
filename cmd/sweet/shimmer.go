package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

const shimmerPeriod = 1600 * time.Millisecond

// 80ms keeps the sweep smooth without redrawing while Sweet is idle.
const shimmerFrameInterval = 80 * time.Millisecond

// Without a themed Gexi pane the sweep keeps its slate-to-blue fallback.
// Under Gexi the base and peak come from the active theme's accent instead.
var (
	shimmerFallbackBase = [3]float64{122, 132, 148}
	shimmerFallbackPeak = [3]float64{0, 122, 255}
	shimmerNeutral      = [3]float64{128, 128, 128}
)

// shimmerAccentShare is how far the resting label sits from neutral gray
// toward the theme accent: enough to carry the theme's hue while keeping the
// resting label muted so the moving accent peak stays clearly visible.
const shimmerAccentShare = 0.18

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
	return shimmerLabel(t.status()) != "" || t.turnLoadingActive()
}

func shimmerPhase(at time.Time) float64 {
	period := shimmerPeriod.Milliseconds()
	p := at.UnixMilli() % period
	if p < 0 {
		p += period
	}
	return float64(p) / float64(period)
}

// shimmerPalette picks the resting base and moving peak of the sweep. A
// Gexi theme accent supplies both so the highlight stays in the current
// theme's colour, and an empty or malformed accent keeps the default pair.
func shimmerPalette(tc themeColors) (base, peak [3]float64) {
	r, g, b, ok := shimmerAccentRGB(tc.accent)
	if !ok {
		return shimmerFallbackBase, shimmerFallbackPeak
	}
	peak = [3]float64{r, g, b}
	for i := range base {
		base[i] = shimmerNeutral[i] + (peak[i]-shimmerNeutral[i])*shimmerAccentShare
	}
	return base, peak
}

// shimmerAccentRGB reads the accent SGR fragment Gexi sends (38;2;r;g;b).
// The six-digit hex conversion has already run by the time it is in
// themeColors; anything else is not a usable truecolor accent.
func shimmerAccentRGB(style string) (r, g, b float64, ok bool) {
	parts := strings.Split(style, ";")
	for i := 0; i+4 < len(parts); i++ {
		if parts[i] != "38" || parts[i+1] != "2" {
			continue
		}
		vals := [3]int{}
		for j := range vals {
			n, err := strconv.Atoi(parts[i+2+j])
			if err != nil || n < 0 || n > 255 {
				return 0, 0, 0, false
			}
			vals[j] = n
		}
		return float64(vals[0]), float64(vals[1]), float64(vals[2]), true
	}
	return 0, 0, 0, false
}

// shimmerSpans paints a soft highlight that sweeps left to right across the
// phase label. Every rune carries an explicit truecolor style so the wave is
// independent of the terminal's default foreground and follows Gexi's
// current theme accent when it provides one.
func (t *tui) shimmerSpans(label string, at time.Time) []sweet.Span {
	runes := []rune(label)
	if len(runes) == 0 {
		return nil
	}
	base, peak := shimmerPalette(t.theme)
	center := -1 + shimmerPhase(at)*float64(len(runes)+2)
	const sigma = 0.55
	spans := make([]sweet.Span, 0, len(runes))
	for i, r := range runes {
		d := float64(i) - center
		intensity := math.Exp(-(d * d) / (2 * sigma * sigma))
		if intensity > 1 {
			intensity = 1
		}
		red := int(math.Round(base[0] + (peak[0]-base[0])*intensity))
		green := int(math.Round(base[1] + (peak[1]-base[1])*intensity))
		blue := int(math.Round(base[2] + (peak[2]-base[2])*intensity))
		spans = append(spans, sweet.Span{
			Text:  string(r),
			Style: fmt.Sprintf("38;2;%d;%d;%d", red, green, blue),
		})
	}
	return spans
}
