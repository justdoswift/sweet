package main

import (
	"time"

	"github.com/justdoswift/sweet/sweet"
)

// thinkingSpinnerFrames is the braille cycle drawn on the row under the
// transcript while a turn waits on the model with nothing to show yet.
const thinkingSpinnerFrames = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"

// spinnerActive reports whether the transcript bottom should animate a
// loading row: the turn is running but neither streamed text nor a tool is
// producing output, so the content area would otherwise sit still while the
// model thinks.
func (t *tui) spinnerActive() bool {
	return t.busy && !t.streaming && !t.toolRunning() && len(t.nestedStarts) == 0
}

// spinnerLine renders the current spinner frame. It shares the footer
// shimmer's frame clock so a single ticker drives every animation and the
// row costs one repaint per frame instead of a second timer.
func (t *tui) spinnerLine(at time.Time) sweet.Line {
	runes := []rune(thinkingSpinnerFrames)
	i := int(at.UnixMilli()/shimmerFrameInterval.Milliseconds()) % len(runes)
	if i < 0 {
		i += len(runes)
	}
	return sweet.Line{{Text: string(runes[i]), Style: "2"}}
}
