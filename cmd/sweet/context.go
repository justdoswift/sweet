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

// contextBadge returns the composer bottom border's context usage label.
// Until a valid assistant usage is known (for example right after compaction)
// it shows Context -- instead of a stale percentage.
func (t *tui) contextBadge() (label, style string, ok bool) {
	if t.contextWindow <= 0 {
		return "", "", false
	}
	if !t.contextKnown {
		return "Context --", "2", true
	}
	percent := (t.contextTokens*100 + t.contextWindow/2) / t.contextWindow
	if percent < 0 {
		percent = 0
	}
	switch {
	case percent >= 90:
		style = "31"
	case percent >= 70:
		style = "33"
	}
	return fmt.Sprintf("Context %d%%", percent), style, true
}

// composerBottomLine draws the input box's bottom border with the context
// usage label tucked in at the right, inside the border like the model on top.
func (t *tui) composerBottomLine(contentW int) sweet.Line {
	label, style, ok := t.contextBadge()
	labelW := sweet.DisplayWidth(label)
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
