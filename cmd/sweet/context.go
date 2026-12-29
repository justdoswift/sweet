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

// composerBottomLine draws the input box's bottom border with the info icon
// in the bottom-left corner and context usage plus average reply speed tucked
// in at the right, inside the border like the model on top. Narrow borders
// drop the status label first, then the icon itself. It returns the icon's
// offset and width inside the content line so clicks can reach it.
func (t *tui) composerBottomLine(contentW int) (line sweet.Line, infoStart, infoW int) {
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
	plain := func() (sweet.Line, int, int) {
		n := contentW - 2
		if n < 0 {
			n = 0
		}
		return sweet.Line{{Text: "╰" + strings.Repeat("─", n) + "╯", Style: "2"}}, -1, 0
	}
	const prefixW = 5 // "╰─ ⓘ "
	if contentW < prefixW+1 {
		return plain()
	}
	labelW := spansWidth(spans)
	line = sweet.Line{{Text: "╰─ ", Style: "2"}, {Text: "ⓘ"}, {Text: " ", Style: "2"}}
	infoStart, infoW = 3, 1
	// The status needs " " + spans + " ─╯" after at least one dash.
	if labelW > 0 && contentW >= labelW+prefixW+5 {
		dashes := contentW - labelW - prefixW - 4
		line = append(line, sweet.Span{Text: strings.Repeat("─", dashes), Style: "2"})
		line = append(line, sweet.Span{Text: " "})
		line = append(line, spans...)
		line = append(line,
			sweet.Span{Text: " "},
			sweet.Span{Text: "─", Style: "2"},
			sweet.Span{Text: "╯", Style: "2"},
		)
		return line, infoStart, infoW
	}
	line = append(line,
		sweet.Span{Text: strings.Repeat("─", contentW-prefixW-1), Style: "2"},
		sweet.Span{Text: "╯", Style: "2"},
	)
	return line, infoStart, infoW
}

// onInfoMouse closes the version popup on any mouse press while it is open;
// a press on the ⓘ icon is handled by clickAt once it is closed.
func (t *tui) onInfoMouse(k keyEvent) bool {
	if !t.infoOpen {
		return false
	}
	if k.release {
		return true
	}
	t.infoOpen = false
	return true
}

// infoLines draws the version and agent popup above the composer, opened by
// clicking the ⓘ icon in the composer's bottom-left corner.
func (t *tui) infoLines(w int) []sweet.Line {
	inner := w - 2
	if inner < 16 {
		return nil
	}
	usable := inner - 2
	border := func(left, right string) sweet.Line {
		return sweet.Line{{Text: left + strings.Repeat("─", inner) + right, Style: "2"}}
	}
	var out []sweet.Line
	out = append(out, border("╭", "╮"))
	addRow := func(spans []sweet.Span) {
		line := sweet.Line{{Text: "│", Style: "2"}, {Text: " "}}
		line = append(line, spans...)
		if pad := usable - spansWidth(spans); pad > 0 {
			line = append(line, sweet.Span{Text: strings.Repeat(" ", pad)})
		}
		line = append(line, sweet.Span{Text: " "}, sweet.Span{Text: "│", Style: "2"})
		out = append(out, line)
	}
	title := "Sweet"
	hint := "Esc 关闭"
	header := []sweet.Span{{Text: title, Style: "1"}}
	if gap := usable - sweet.DisplayWidth(title) - sweet.DisplayWidth(hint); gap >= 2 {
		header = append(header, sweet.Span{Text: strings.Repeat(" ", gap)}, sweet.Span{Text: hint, Style: "2"})
	}
	addRow(header)
	out = append(out, border("├", "┤"))
	rows := [][2]string{
		{"版本", sweet.Version},
		{"Agent", agentDisplayLabel(t.agentDisplayName())},
	}
	for _, row := range rows {
		label := fitText(row[0], 8)
		pad := 8 - sweet.DisplayWidth(label) + 2
		if pad < 2 {
			pad = 2
		}
		addRow([]sweet.Span{
			{Text: label, Style: "2"},
			{Text: strings.Repeat(" ", pad)},
			{Text: row[1]},
		})
	}
	out = append(out, border("╰", "╯"))
	return out
}
