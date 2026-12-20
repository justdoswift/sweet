package main

import (
	"strconv"
	"strings"

	"github.com/justdoswift/sweet/sweet"
)

type frameOutput struct {
	width, height        int
	screen               []sweet.Line
	cursorRow, cursorCol int
}

type rowScroll struct {
	dir    int // 1 scrolls content up (CSI S), -1 down (CSI T)
	k      int
	top    int
	bottom int
}

func (t *tui) frame() string {
	f := t.buildFrame()
	if f == nil {
		return ""
	}
	return t.encodeFull(f, t.rawRows(f))
}

func (t *tui) renderNext() string {
	f := t.buildFrame()
	if f == nil {
		t.renderReady = false
		return ""
	}
	rows := t.rawRows(f)
	if !t.renderReady || t.renderW != f.width || t.renderH != f.height || len(t.renderRows) != f.height+1 {
		out := t.encodeFull(f, rows)
		t.saveRender(f, rows)
		return out
	}
	sameRows := true
	for row := 1; row <= f.height; row++ {
		if rows[row] != t.renderRows[row] {
			sameRows = false
			break
		}
	}
	if sameRows {
		if t.renderCursorRow == f.cursorRow && t.renderCursorCol == f.cursorCol {
			return ""
		}
		out := "\x1b[?25l\x1b[?2026h" + cursorSequence(f) + "\x1b[?25h\x1b[?2026l"
		t.saveRender(f, rows)
		return out
	}
	scroll, useScroll := findRowScroll(t.renderRows, rows, f.height)
	var b strings.Builder
	b.WriteString("\x1b[?25l\x1b[?2026h")
	if useScroll {
		if scroll.dir > 0 {
			b.WriteString("\x1b[" + strconv.Itoa(scroll.top) + ";" + strconv.Itoa(scroll.bottom) + "r\x1b[" + strconv.Itoa(scroll.top) + ";1H\x1b[" + strconv.Itoa(scroll.k) + "M\x1b[r")
		} else {
			b.WriteString("\x1b[" + strconv.Itoa(scroll.top) + ";" + strconv.Itoa(scroll.bottom) + "r\x1b[" + strconv.Itoa(scroll.top) + ";1H\x1b[" + strconv.Itoa(scroll.k) + "L\x1b[r")
		}
	}
	for row := 1; row <= f.height; row++ {
		if rows[row] == baselineRow(t.renderRows, row, f.height, scroll, useScroll) {
			continue
		}
		writeRowUpdate(&b, row, rows[row])
	}
	b.WriteString(cursorSequence(f))
	b.WriteString("\x1b[?25h\x1b[?2026l")
	t.saveRender(f, rows)
	return b.String()
}

func (t *tui) saveRender(f *frameOutput, rows []string) {
	t.renderReady = true
	t.renderRows = rows
	t.renderW, t.renderH = f.width, f.height
	t.renderCursorRow, t.renderCursorCol = f.cursorRow, f.cursorCol
}

func (t *tui) rawRows(f *frameOutput) []string {
	rows := make([]string, f.height+1)
	for row := 1; row <= f.height; row++ {
		if line := f.screen[row]; len(line) > 0 {
			rows[row] = themeANSI(clipLine(line, f.width), t.theme)
		}
	}
	return rows
}

func (t *tui) encodeFull(f *frameOutput, rows []string) string {
	var b strings.Builder
	b.WriteString("\x1b[?25l\x1b[?2026h")
	for row := 1; row <= f.height; row++ {
		writeRowUpdate(&b, row, rows[row])
	}
	b.WriteString(cursorSequence(f))
	b.WriteString("\x1b[?25h\x1b[?2026l")
	return b.String()
}

func cursorSequence(f *frameOutput) string {
	return "\x1b[" + strconv.Itoa(f.cursorRow) + ";" + strconv.Itoa(f.cursorCol) + "H"
}

func writeRowUpdate(b *strings.Builder, row int, raw string) {
	b.WriteString("\x1b[" + strconv.Itoa(row) + ";1H\x1b[0m\x1b[K")
	if raw != "" {
		b.WriteString(raw)
		b.WriteString("\x1b[0m")
	}
}

func baselineRow(prev []string, row, height int, s rowScroll, scrolled bool) string {
	if scrolled && row >= s.top && row <= s.bottom {
		if s.dir > 0 {
			if row+s.k <= s.bottom {
				return prev[row+s.k]
			}
			return ""
		}
		if row-s.k >= s.top {
			return prev[row-s.k]
		}
		return ""
	}
	return prev[row]
}

func rowChangesAfter(prev, cur []string, height int, s rowScroll, scrolled bool) int {
	changed := 0
	for row := 1; row <= height; row++ {
		if cur[row] != baselineRow(prev, row, height, s, scrolled) {
			changed++
		}
	}
	return changed
}

// findRowScroll detects a vertical shift covering enough rows that scrolling a
// terminal region and repainting only exposed/changed rows is cheaper than
// repainting every shifted row. It returns the best candidate when it saves
// at least one row update after paying for the scroll command.
func findRowScroll(prev, cur []string, height int) (rowScroll, bool) {
	baseChanged := rowChangesAfter(prev, cur, height, rowScroll{}, false)
	best := rowScroll{}
	bestSaved := 0
	maxShift := height / 2
	if maxShift > 8 {
		maxShift = 8
	}
	for k := 1; k <= maxShift; k++ {
		for _, dir := range []int{1, -1} {
			for top := 1; top+k <= height; {
				match := func(off int) bool {
					if dir > 0 {
						return cur[top+off] == prev[top+off+k]
					}
					return cur[top+off+k] == prev[top+off]
				}
				if !match(0) {
					top++
					continue
				}
				run := 0
				for top+run+k <= height && match(run) {
					run++
				}
				if run >= 4 {
					s := rowScroll{dir: dir, k: k, top: top, bottom: top + run - 1 + k}
					after := rowChangesAfter(prev, cur, height, s, true)
					if saved := baseChanged - after - 1; saved > bestSaved {
						best, bestSaved = s, saved
					}
				}
				top += run
			}
		}
	}
	return best, bestSaved > 0
}
