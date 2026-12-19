package main

import (
	"fmt"
	"strings"

	"github.com/justdoswift/sweet/sweet"
)

// contextTokenCount follows Pi's calculateContextTokens: prefer the provider's
// totalTokens and fall back to the four usage components.
func contextTokenCount(u *sweet.Usage) int {
	if u == nil {
		return 0
	}
	if u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return u.Input + u.Output + u.CacheRead + u.CacheWrite
}

// contextPercent returns the rounded context usage shown in the composer.
// ok is false until both the model window and a valid usage are known.
func (t *tui) contextPercent() (percent int, ok bool) {
	if t.contextWindow <= 0 || !t.contextKnown {
		return 0, false
	}
	percent = (t.contextTokens*100 + t.contextWindow/2) / t.contextWindow
	if percent < 0 {
		percent = 0
	}
	return percent, true
}

// contextBadge returns the composer bottom border's context usage label.
// Until a valid assistant usage is known (for example right after compaction)
// it shows Context -- instead of a stale percentage.
func (t *tui) contextBadge() (label, style string, ok bool) {
	if t.contextWindow <= 0 {
		return "", "", false
	}
	percent, known := t.contextPercent()
	if !known {
		return "Context --", "2", true
	}
	switch {
	case percent >= 90:
		style = "31"
	case percent >= 70:
		style = "@warning"
	}
	return fmt.Sprintf("Context %d%%", percent), style, true
}

// composerBottomLine draws the input box's bottom border with the context
// usage label tucked in at the right, inside the border like the model on top.
func (t *tui) composerBottomLine(contentW int) sweet.Line {
	label, style, ok := t.compactionBadge()
	if !ok {
		label, style, ok = t.contextBadge()
	}
	labelW := sweet.DisplayWidth(label)
	if ok && contentW < labelW+6 {
		if i := strings.Index(label, " · "); i >= 0 {
			label = label[:i]
			labelW = sweet.DisplayWidth(label)
		}
	}
	if !ok || contentW < labelW+6 {
		n := contentW - 2
		if n < 0 {
			n = 0
		}
		return sweet.Line{{Text: "╰" + strings.Repeat("─", n) + "╯", Style: "2"}}
	}
	dashes := contentW - labelW - 5
	line := sweet.Line{{Text: "╰" + strings.Repeat("─", dashes), Style: "2"}}
	line = append(line,
		sweet.Span{Text: " "},
		sweet.Span{Text: label, Style: style},
		sweet.Span{Text: " "},
		sweet.Span{Text: "─", Style: "2"},
		sweet.Span{Text: "╯", Style: "2"},
	)
	return line
}
