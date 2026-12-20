package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

var incRegionRe = regexp.MustCompile("\\x1b\\[[0-9]+;[0-9]+r")
var incScrollUpRe = regexp.MustCompile("\\x1b\\[[0-9]+M")
var incScrollDownRe = regexp.MustCompile("\\x1b\\[[0-9]+L")

func TestIncrementalFirstFrameMatchesFullAndIdleIsSilent(t *testing.T) {
	ui := &tui{width: 80, height: 20, model: "m", input: []rune("hello"), cursor: 5}
	full := ui.frame()
	first := ui.renderNext()
	if first != full {
		t.Fatalf("first incremental frame differs from full frame:\nfirst=%q\nfull =%q", first, full)
	}
	if out := ui.renderNext(); out != "" {
		t.Fatalf("idle frame emitted output: %q", out)
	}
	// Moving the caret does not repaint rows, only positions the cursor.
	ui.cursor = 4
	out := ui.renderNext()
	if !strings.Contains(out, "\x1b[19;") || strings.Contains(out, "\x1b[19;1H") {
		t.Fatalf("caret-only output = %q", out)
	}
}

func TestIncrementalEmitsOnlyChangedInputRow(t *testing.T) {
	ui := &tui{width: 80, height: 20, model: "m", input: []rune("hello"), cursor: 5}
	ui.renderNext()
	ui.input = []rune("hello!")
	ui.cursor = 6
	out := ui.renderNext()
	if !strings.Contains(out, "\x1b[19;1H") || !strings.Contains(out, "hello!") {
		t.Fatalf("input update missing changed row: %q", out)
	}
	for _, unchanged := range []string{"\x1b[18;1H", "\x1b[20;1H", "\x1b[1;1H"} {
		if strings.Contains(out, unchanged) {
			t.Fatalf("input update repainted unchanged row %q: %q", unchanged, out)
		}
	}
	if len(out) > 500 {
		t.Fatalf("single-row update unexpectedly large (%d bytes): %q", len(out), out)
	}
}

func TestIncrementalResizeFallsBackToFullFrame(t *testing.T) {
	ui := &tui{width: 80, height: 20, model: "m", input: []rune("hello"), cursor: 5}
	ui.renderNext()
	ui.width, ui.height = 100, 24
	out := ui.renderNext()
	full := ui.frame()
	if out != full {
		t.Fatalf("resize output is not a full frame:\nresize=%q\nfull  =%q", out, full)
	}
	if !strings.Contains(out, "\x1b[1;1H") || !strings.Contains(out, "\x1b[24;1H") {
		t.Fatalf("resize frame missing first/last row: %q", out)
	}
}

func TestIncrementalThemeChangeRepaintsAffectedRowsOnly(t *testing.T) {
	ui := &tui{width: 80, height: 20, model: "m", items: []item{{kind: itemUser, text: "hello"}}}
	ui.renderNext()
	ui.theme = themeColors{accent: "38;2;255;0;0"}
	out := ui.renderNext()
	if !strings.Contains(out, "38;2;255;0;0") {
		t.Fatalf("theme update did not emit themed changed row: %q", out)
	}
	if strings.Contains(out, "\x1b[20;1H") {
		t.Fatalf("theme update repainted unchanged composer bottom: %q", out)
	}
}

func TestIncrementalTooSmallResetsForFullFrameAfterRestore(t *testing.T) {
	ui := &tui{width: 80, height: 20, model: "m", input: []rune("hello"), cursor: 5}
	ui.renderNext()
	ui.width, ui.height = 10, 4
	if out := ui.renderNext(); out != "" {
		t.Fatalf("too-small frame emitted output: %q", out)
	}
	ui.width, ui.height = 80, 20
	out := ui.renderNext()
	if out != ui.frame() {
		t.Fatalf("restored frame was not full: %q", out)
	}
}

func TestRowScrollDetectionUpAndDown(t *testing.T) {
	h := 10
	prev := make([]string, h+1)
	curDown := make([]string, h+1)
	curUp := make([]string, h+1)
	for i := 1; i <= h; i++ {
		prev[i] = fmt.Sprintf("row-%02d", i)
	}
	curDown[1] = "fresh-top"
	for i := 1; i < h; i++ {
		curDown[i+1] = prev[i]
	}
	curUp[h] = "fresh-bottom"
	for i := 2; i <= h; i++ {
		curUp[i-1] = prev[i]
	}
	down, ok := findRowScroll(prev, curDown, h)
	if !ok || down.dir != -1 || down.k != 1 || down.top != 1 || down.bottom != h {
		t.Fatalf("scroll down detection = %+v ok=%v", down, ok)
	}
	up, ok := findRowScroll(prev, curUp, h)
	if !ok || up.dir != 1 || up.k != 1 || up.top != 1 || up.bottom != h {
		t.Fatalf("scroll up detection = %+v ok=%v", up, ok)
	}
}

func TestIncrementalScrollRegionOnTranscriptScroll(t *testing.T) {
	var lines []string
	for i := 0; i < 40; i++ {
		lines = append(lines, fmt.Sprintf("transcript row %02d", i+1))
	}
	ui := &tui{width: 80, height: 20, model: "m", items: []item{{kind: itemUser, text: strings.Join(lines, "\n")}}}
	full := ui.renderNext()
	ui.scroll = 1
	down := ui.renderNext()
	if !incRegionRe.MatchString(down) || !incScrollDownRe.MatchString(down) {
		t.Fatalf("scroll down did not use a scroll region: %q", down)
	}
	if len(down) >= len(full) {
		t.Fatalf("scroll down frame not smaller: %d >= %d", len(down), len(full))
	}
	ui.scroll = 0
	up := ui.renderNext()
	if !incScrollUpRe.MatchString(up) {
		t.Fatalf("scroll up did not use a scroll region: %q", up)
	}
}
