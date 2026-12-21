package main

import (
	"fmt"
	"sort"
	"time"
)

// Sweet measures a reply's speed the way Magpie's usage.DecodeOf does: the
// reply's output tokens over its decode window, from its first output of any
// kind to its end. Reasoning and tool-call tokens count as output. A reply
// whose reasoning was counted but never streamed is credited with its answer
// alone, from its first text. Windows too short or too fast to be a stream,
// and replies a vendor held back and let go in one burst, tell no speed.
const (
	minMeasuredDecodeMs = int64(100)
	maxMeasuredSpeed    = int64(10000)
	heldShare           = int64(4)
	thinkPace           = int64(20)
	heldWindowMs        = int64(1000)
)

// replyTiming is one reply's timing as Sweet observed it at its own end of
// the stream. Durations are measured from the request's start. A zero
// FirstReasoning means no reasoning stream was seen; a zero FirstText means
// no answer text arrived (a reply of reasoning and a tool call, say). Flow is
// how long the reply's content took to come, from a tenth of its content to
// nine tenths spread over the whole; zero when stream timing is unknown.
type replyTiming struct {
	Total          time.Duration
	FirstToken     time.Duration
	FirstReasoning time.Duration
	FirstText      time.Duration
	Flow           time.Duration
}

// measuredReplySpeed applies Magpie's per-reply rules (usage.DecodeOf) to one
// reply. It reports false when the reply's timing cannot tell a speed.
func measuredReplySpeed(output, reasoning int, tm replyTiming) (float64, bool) {
	ms := tm.Total.Milliseconds()
	ttft := tm.FirstToken.Milliseconds()
	if ttft <= 0 {
		return 0, false
	}
	think := tm.FirstReasoning.Milliseconds()
	firstText := tm.FirstText.Milliseconds()
	flow := tm.Flow.Milliseconds()

	tokens := output
	start, from := ttft, ttft
	answer := output - reasoning
	if reasoning > 0 && firstText > 0 {
		from = firstText
		switch {
		case think <= 0:
			// Reasoning counted but never streamed: the answer alone, from
			// its first text.
			tokens, start = answer, firstText
		case reasoning > output:
			return 0, false
		case think < start:
			start = think
		}
	}
	w := ms - start
	if tokens <= 0 || w < minMeasuredDecodeMs || int64(tokens)*1000 > maxMeasuredSpeed*w {
		return 0, false
	}
	tail := ms - from
	if flow > 0 && flow*heldShare < tail {
		return 0, false
	}
	if w < heldWindowMs && start > heldShare*w {
		return 0, false
	}
	if reasoning > 0 && firstText > 0 && int64(answer)*(firstText-ttft) > thinkPace*int64(reasoning)*tail {
		return 0, false
	}
	return float64(int64(tokens)*1000) / float64(w), true
}

// streamMark is one point on the content timeline of the reply being
// streamed: the cumulative bytes of reasoning, answer and tool-call
// arguments received by at. tui records one per non-empty delta.
type streamMark struct {
	at     time.Time
	length int
}

// contentFlow estimates Magpie's flow: the time between a tenth and nine
// tenths of the content arriving, spread over the whole content. Zero when
// no content or fewer than two distinct points were timed.
func contentFlow(marks []streamMark) time.Duration {
	if len(marks) == 0 {
		return 0
	}
	total := marks[len(marks)-1].length
	if total <= 0 {
		return 0
	}
	tenth := (total + 9) / 10
	nine := (total*9 + 9) / 10
	var t10, t90 time.Time
	for _, m := range marks {
		if t10.IsZero() && m.length >= tenth {
			t10 = m.at
		}
		if m.length >= nine {
			t90 = m.at
			break
		}
	}
	if t10.IsZero() || t90.IsZero() {
		return 0
	}
	span := t90.Sub(t10)
	if span <= 0 {
		// No time passed between a tenth and nine tenths of the content:
		// too little was seen to tell how its writing flowed.
		return 0
	}
	// The span covered 80% of the content; spread it over the whole.
	return time.Duration(float64(span) / 0.8)
}

func diffSpeedSamples(a, b []float64) []float64 {
	if len(a) <= len(b) {
		return nil
	}
	return append([]float64(nil), a[len(b):]...)
}

// latestReplySpeed returns the most recent completed reply's speed, matching
// Magpie's per-request row rather than a session-wide aggregate.
func latestReplySpeed(samples []float64) (float64, bool) {
	if len(samples) == 0 {
		return 0, false
	}
	return samples[len(samples)-1], true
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
// under 100K and using whole K for larger values, as in 200K词元/秒.
func formatTokenSpeed(speed float64) string {
	if speed <= 0 {
		return "--"
	}
	switch {
	case speed < 999.5:
		return fmt.Sprintf("%.0f词元/秒", speed)
	case speed < 99950:
		return fmt.Sprintf("%.1fK词元/秒", speed/1000)
	default:
		return fmt.Sprintf("%.0fK词元/秒", speed/1000)
	}
}

// speedStyle maps a measured mean speed to a warm-to-cool five-band scale:
// red below 50, orange 50-99.9, green 100-149.9, cyan 150-249.9 and blue
// at 250 and above. Truecolor SGR is kept intact by resolveThemeStyle so the
// speed meaning stays stable in every Gexi theme.
func speedStyle(speed float64) string {
	switch {
	case speed < 50:
		return "38;2;229;72;77" // red #e5484d
	case speed < 100:
		return "38;2;245;158;11" // orange #f59e0b
	case speed < 150:
		return "38;2;48;164;108" // green #30a46c
	case speed < 250:
		return "38;2;14;165;198" // cyan #0ea5c6
	default:
		return "38;2;59;130;246" // blue #3b82f6
	}
}

func (t *tui) speedBadge() (label, style string, ok bool) {
	speed, ok := latestReplySpeed(t.stats.speedSamples)
	if !ok {
		return "--", "2", false
	}
	return formatTokenSpeed(speed), speedStyle(speed), true
}
