package main

import (
	"fmt"
	"sort"
	"time"
)

// Magpie measures one reply as its output tokens over the decode window after
// the first token, then reports the median of those reply speeds instead of
// pooled tokens over pooled time. Very short windows and impossible bursts
// cannot tell a streaming speed and are left out of the statistic.
const (
	minMeasuredDecode = 100 * time.Millisecond
	maxMeasuredSpeed  = 10000.0
)

func measuredReplySpeed(tokens int, decode time.Duration) (float64, bool) {
	if tokens <= 0 || decode < minMeasuredDecode {
		return 0, false
	}
	speed := float64(tokens) / decode.Seconds()
	if speed > maxMeasuredSpeed {
		return 0, false
	}
	return speed, true
}

func diffSpeedSamples(a, b []float64) []float64 {
	if len(a) <= len(b) {
		return nil
	}
	return append([]float64(nil), a[len(b):]...)
}

// medianSpeed returns the median of the measured reply speeds. The input is
// copied so callers keep their session history unchanged.
func medianSpeed(samples []float64) (float64, bool) {
	if len(samples) == 0 {
		return 0, false
	}
	cp := append([]float64(nil), samples...)
	sort.Float64s(cp)
	mid := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[mid], true
	}
	return (cp[mid-1] + cp[mid]) / 2, true
}

// formatTokenSpeed renders tokens per second compactly, keeping one decimal
// under 100K and using whole K for larger values, as in 200K/秒.
func formatTokenSpeed(speed float64) string {
	if speed <= 0 {
		return "--"
	}
	switch {
	case speed < 999.5:
		return fmt.Sprintf("%.0f/秒", speed)
	case speed < 99950:
		return fmt.Sprintf("%.1fK/秒", speed/1000)
	default:
		return fmt.Sprintf("%.0fK/秒", speed/1000)
	}
}

// speedStyle maps a measured mean speed to the six fixed bands: red below 50,
// orange 50-99.9, green 100-149.9, pink 150-199.9, purple 200-249.9, blue at
// 250 and above. Truecolor SGR is kept intact by resolveThemeStyle so these
// bands remain the same in every Gexi theme.
func speedStyle(speed float64) string {
	switch {
	case speed < 50:
		return "38;2;239;68;68" // red #ef4444
	case speed < 100:
		return "38;2;245;158;11" // orange #f59e0b
	case speed < 150:
		return "38;2;34;197;94" // green #22c55e
	case speed < 200:
		return "38;2;236;72;153" // pink #ec4899
	case speed < 250:
		return "38;2;168;85;247" // purple #a855f7
	default:
		return "38;2;59;130;246" // blue #3b82f6
	}
}

func (t *tui) speedBadge() (label, style string, ok bool) {
	speed, ok := medianSpeed(t.stats.speedSamples)
	if !ok {
		return "--", "2", false
	}
	return formatTokenSpeed(speed), speedStyle(speed), true
}
