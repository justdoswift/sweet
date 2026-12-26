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
// it shows -- instead of a stale percentage.
func (t *tui) contextBadge() (label, style string, ok bool) {
	if t.contextWindow <= 0 {
		return "", "", false
	}
	percent, known := t.contextPercent()
	if !known {
		return "--", "2", true
	}
	switch {
	case percent >= 90:
		style = "31"
	case percent >= 70:
		style = "@warning"
	}
	return fmt.Sprintf("%d%%", percent), style, true
}

// bottomStatusSpans builds the composer's bottom-border status: compaction
// progress while running, otherwise the context percentage followed by the
// average reply speed. A known context keeps a -- speed placeholder until
// the first measured reply arrives.
func (t *tui) bottomStatusSpans() sweet.Line {
	if spans, ok := t.compactionStatusSpans(); ok {
		return spans
	}
	ctxLabel, ctxStyle, ctxOK := t.contextBadge()
	speedLabel, speedStyle, speedOK := t.speedBadge()
	if !ctxOK && !speedOK {
		return nil
	}
	var spans sweet.Line
	if ctxOK {
		spans = append(spans, sweet.Span{Text: ctxLabel, Style: ctxStyle})
	}
	if ctxOK || speedOK {
		if len(spans) > 0 {
			spans = append(spans, sweet.Span{Text: " · ", Style: "2"})
		}
		if !speedOK {
			speedLabel, speedStyle = "--", "2"
		}
		spans = append(spans, sweet.Span{Text: speedLabel, Style: speedStyle})
	}
	return spans
}

// composerBottomLine draws the input box's bottom border with context usage
// and average reply speed tucked in at the right, inside the border like the
// model on top. Narrow borders drop speed first, then the compaction elapsed
// time, before giving up the whole status label.
func (t *tui) composerBottomLine(contentW int) sweet.Line {
	spans := t.bottomStatusSpans()
	if len(spans) > 0 && contentW < spansWidth(spans)+6 {
		if len(spans) == 1 {
			if i := strings.Index(spans[0].Text, " · "); i >= 0 {
				spans = sweet.Line{{Text: spans[0].Text[:i], Style: spans[0].Style}}
			}
		} else {
			for i := len(spans) - 1; i >= 0; i-- {
				if spans[i].Text == " · " {
					spans = spans[:i]
					break
				}
			}
		}
	}
	labelW := spansWidth(spans)
	badge := strings.TrimSpace(t.agentDisplayName())
	badgeW := sweet.DisplayWidth(badge)
	if labelW > 0 && badge != "" {
		// Embed the active agent at the bottom-left, opposite the context
		// and speed status on the right. On narrow screens use a tighter
		// layout, and if both still do not fit keep the status label (the
		// composer's progress/context state takes priority over the badge).
		if contentW >= badgeW+labelW+9 {
			dashes := contentW - badgeW - labelW - 8
			line := sweet.Line{{Text: "╰", Style: "2"}, {Text: "─ ", Style: "2"}, {Text: badge, Style: "1"}, {Text: " "}}
			if dashes > 0 {
				line = append(line, sweet.Span{Text: strings.Repeat("─", dashes), Style: "2"})
			}
			line = append(line, sweet.Span{Text: " "})
			line = append(line, spans...)
			line = append(line,
				sweet.Span{Text: " "},
				sweet.Span{Text: "─", Style: "2"},
				sweet.Span{Text: "╯", Style: "2"},
			)
			return line
		}
		if contentW >= badgeW+labelW+6 {
			dashes := contentW - badgeW - labelW - 6
			line := sweet.Line{{Text: "╰", Style: "2"}, {Text: badge, Style: "1"}, {Text: " "}}
			if dashes > 0 {
				line = append(line, sweet.Span{Text: strings.Repeat("─", dashes), Style: "2"})
			}
			line = append(line, sweet.Span{Text: " "})
			line = append(line, spans...)
			line = append(line,
				sweet.Span{Text: " "},
				sweet.Span{Text: "─", Style: "2"},
				sweet.Span{Text: "╯", Style: "2"},
			)
			return line
		}
	}
	if labelW == 0 && badge != "" && contentW >= badgeW+6 {
		n := contentW - badgeW - 6
		line := sweet.Line{{Text: "╰", Style: "2"}, {Text: "─ ", Style: "2"}, {Text: badge, Style: "1"}, {Text: " "}}
		if n > 0 {
			line = append(line, sweet.Span{Text: strings.Repeat("─", n), Style: "2"})
		}
		line = append(line, sweet.Span{Text: "─", Style: "2"}, sweet.Span{Text: "╯", Style: "2"})
		return line
	}
	if labelW == 0 || contentW < labelW+6 {
		n := contentW - 2
		if n < 0 {
			n = 0
		}
		return sweet.Line{{Text: "╰" + strings.Repeat("─", n) + "╯", Style: "2"}}
	}
	dashes := contentW - labelW - 5
	line := sweet.Line{{Text: "╰" + strings.Repeat("─", dashes), Style: "2"}}
	line = append(line, sweet.Span{Text: " "})
	line = append(line, spans...)
	line = append(line,
		sweet.Span{Text: " "},
		sweet.Span{Text: "─", Style: "2"},
		sweet.Span{Text: "╯", Style: "2"},
	)
	return line
}
