package main

import (
	"strings"
	"testing"
)

func spacingScreenLines(view *tui) []string {
	view.frame()
	out := make([]string, view.height)
	for row := 1; row <= view.height; row++ {
		out[row-1] = strings.TrimSpace(lineText(view.screen[row]))
	}
	return out
}

func spacingRowOf(lines []string, text string) int {
	for i, l := range lines {
		if strings.Contains(l, text) {
			return i
		}
	}
	return -1
}

func TestTranscriptAndComposerGapsAreUniform(t *testing.T) {
	view := &tui{
		width: 80, height: 30, model: "m", input: []rune("hi"),
		items: []item{
			{kind: itemUser, text: "first question"},
			{kind: itemAssistant, text: "first paragraph\n\nsecond paragraph\n\n- item one\n- item two\n\nthird paragraph"},
			{kind: itemNote, text: "turn note"},
		},
	}
	lines := spacingScreenLines(view)
	row := func(text string) int {
		if r := spacingRowOf(lines, text); r >= 0 {
			return r
		}
		t.Fatalf("screen is missing %q:\n%s", text, strings.Join(lines, "\n"))
		return -1
	}
	gapBetween := func(before, after string) int {
		return row(after) - row(before) - 1
	}
	for _, pair := range [][2]string{
		{"first question", "first paragraph"},
		{"first paragraph", "second paragraph"},
		{"second paragraph", "• item one"},
		{"• item two", "third paragraph"},
		{"third paragraph", "turn note"},
		{"turn note", "╭"},
	} {
		if got := gapBetween(pair[0], pair[1]); got != contentGapY {
			t.Errorf("gap between %q and %q = %d rows, want %d:\n%s", pair[0], pair[1], got, contentGapY, strings.Join(lines, "\n"))
		}
	}
	if got := gapBetween("• item one", "• item two"); got != 0 {
		t.Errorf("gap between list items = %d rows, want tight list (0):\n%s", got, strings.Join(lines, "\n"))
	}
}

func TestPanelGapsMatchTranscriptGaps(t *testing.T) {
	view := &tui{
		width: 80, height: 30, model: "m", statsOpen: true,
		items: []item{{kind: itemUser, text: "last line"}},
	}
	lines := spacingScreenLines(view)
	last := spacingRowOf(lines, "last line")
	if last < 0 || view.pickerTop <= 0 || view.pickerBottom <= 0 {
		t.Fatalf("layout missing: last=%d picker=%d..%d\n%s", last, view.pickerTop, view.pickerBottom, strings.Join(lines, "\n"))
	}
	if got := view.pickerTop - 1 - last - 1; got != contentGapY {
		t.Errorf("gap between transcript and panel = %d rows, want %d:\n%s", got, contentGapY, strings.Join(lines, "\n"))
	}
	composer := -1
	for i, l := range lines {
		if strings.Contains(l, "╭") {
			composer = i
		}
	}
	if composer < 0 {
		t.Fatalf("no composer top border:\n%s", strings.Join(lines, "\n"))
	}
	if got := composer - (view.pickerBottom - 1) - 1; got != contentGapY {
		t.Errorf("gap between panel and composer = %d rows, want %d:\n%s", got, contentGapY, strings.Join(lines, "\n"))
	}
}
