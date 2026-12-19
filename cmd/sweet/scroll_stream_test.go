package main

import (
	"fmt"
	"strings"
	"testing"
)

func transcriptScreen(view *tui) []string {
	view.frame()
	out := make([]string, 0, 9)
	for row := 1; row <= 9; row++ {
		out = append(out, lineText(view.screen[row]))
	}
	return out
}

func TestScrolledTranscriptStaysAnchoredWhileStreaming(t *testing.T) {
	view := &tui{width: 80, height: 12, model: "m"}
	for i := 0; i < 20; i++ {
		view.items = append(view.items, item{kind: itemUser, text: fmt.Sprintf("old line %02d", i)})
	}
	view.frame() // establish the baseline transcript height
	view.onKey(keyEvent{kind: keyMouse, button: 64, y: 4})
	view.onKey(keyEvent{kind: keyMouse, button: 64, y: 4})
	if view.scroll != 6 {
		t.Fatalf("scroll after two wheel-up steps = %d, want 6", view.scroll)
	}
	before := transcriptScreen(view)
	scrollBefore := view.scroll

	// Simulate the assistant streaming several new lines while the user reads
	// above the tail.
	view.items = append(view.items, item{kind: itemAssistant, text: "new streaming output\nwhich keeps growing"})
	after := transcriptScreen(view)
	if view.scroll <= scrollBefore {
		t.Fatalf("scroll = %d after streaming, want it grown from %d to keep the viewport anchored", view.scroll, scrollBefore)
	}
	if strings.Join(before, "\n") != strings.Join(after, "\n") {
		t.Fatalf("streaming moved the scrolled viewport:\n--- before ---\n%s\n--- after ---\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
	}

	// Scrolling back to the bottom resumes following the newest output.
	view.scroll = 0
	view.frame()
	view.items = append(view.items, item{kind: itemAssistant, text: "newest tail line"})
	view.frame()
	transcript := strings.Join(transcriptScreen(view), "\n")
	if !strings.Contains(transcript, "newest tail line") {
		t.Fatalf("bottom viewport did not follow new output:\n%s", transcript)
	}
}
