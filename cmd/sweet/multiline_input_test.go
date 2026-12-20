package main

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/justdoswift/sweet/sweet"
)

func TestNewlineKeyInsertsNewlineWithoutSubmitting(t *testing.T) {
	tui := &tui{width: 80}
	tui.onKey(keyEvent{kind: keyRune, r: 'a'})
	tui.onKey(keyEvent{kind: keyNewline})
	tui.onKey(keyEvent{kind: keyRune, r: 'b'})
	if got := string(tui.input); got != "a\nb" {
		t.Fatalf("input = %q, want a\\nb", got)
	}
	if len(tui.items) != 0 {
		t.Fatalf("newline submitted input: items=%+v", tui.items)
	}
	if tui.cursor != 3 {
		t.Fatalf("cursor = %d, want 3", tui.cursor)
	}
}

func TestInsertTextNormalizesTabsAndControls(t *testing.T) {
	tui := &tui{width: 80}
	tui.insertText("a\tb\r\nc\x07d\rE")
	if got, want := string(tui.input), "a    b\ncd\nE"; got != want {
		t.Fatalf("input = %q, want %q", got, want)
	}
	if tui.cursor != len([]rune("a    b\ncd\nE")) {
		t.Fatalf("cursor = %d, want end of normalized input", tui.cursor)
	}
}

func TestComposerWrapsLongInputInsideBorder(t *testing.T) {
	cases := []struct {
		name  string
		width int
		text  string
	}{
		{"ascii", 80, strings.Repeat("abcdefghij", 20)},
		{"cjk", 80, strings.Repeat("中文内容", 15)},
		{"narrow", 60, strings.Repeat("请检查这个非常长的输入是否会在输入框内换行 ", 5)},
		{"wide", 122, strings.Repeat("abcdefghij", 25)},
		{"tabs", 80, strings.Repeat("col1\tcol2\t", 12)},
	}
	for _, tc := range cases {
		tui := &tui{width: tc.width, height: 20, model: "M"}
		tui.insertText(tc.text)
		if strings.ContainsRune(string(tui.input), '\t') {
			t.Fatalf("%s: input still contains a tab", tc.name)
		}
		rows := frameSegments(tui.frame())
		topRow := -1
		for row := 1; row < tui.height; row++ {
			if text := strings.Join(rows[row], ""); strings.Contains(text, "╭") {
				topRow = row
				break
			}
		}
		if topRow < 0 {
			t.Fatalf("%s: composer top border not found", tc.name)
		}
		top := strings.Join(rows[topRow], "")
		boxW := sweet.DisplayWidth(top)
		if boxW == 0 || boxW > tc.width {
			t.Fatalf("%s: top border width = %d, terminal = %d", tc.name, boxW, tc.width)
		}
		inputRows := 0
		for row := topRow + 1; row < tui.height; row++ {
			line := strings.Join(rows[row], "")
			if got := sweet.DisplayWidth(line); got != boxW {
				t.Errorf("%s: row %d width = %d, want %d: %q", tc.name, row, got, boxW, line)
			}
			trimmed := strings.TrimLeft(line, " ")
			if !strings.HasPrefix(trimmed, "│") || !strings.HasSuffix(line, "│") {
				t.Errorf("%s: row %d lost a composer border: %q", tc.name, row, line)
			}
			inputRows++
		}
		if inputRows < 2 {
			t.Errorf("%s: long input used %d composer rows, want at least 2", tc.name, inputRows)
		}
	}
}

func TestInputCursorForSoftWrap(t *testing.T) {
	row, col := inputCursorForInput([]rune("一二三四五六七八九十"), 10, 5, 2)
	if row != 1 || col != 0 {
		t.Fatalf("cursor at wrap = (%d,%d), want (1,0)", row, col)
	}
}

func TestInputWindowExpandsUpToThreeLinesAndFollowsCursor(t *testing.T) {
	rs := []rune("1\n2\n3\n4\n5")
	lines, start, row, col := inputWindow(rs, 80, len(rs), 3)
	if len(lines) != 3 || start != 2 || row != 2 || col != 1 {
		t.Fatalf("window = %d lines start=%d cursor=(%d,%d), want 3 lines start=2 cursor=(2,1)", len(lines), start, row, col)
	}
	lines, start, row, col = inputWindow(rs, 80, 0, 3)
	if len(lines) != 3 || start != 0 || row != 0 || col != 0 {
		t.Fatalf("top window = %d lines start=%d cursor=(%d,%d), want 3 lines start=0 cursor=(0,0)", len(lines), start, row, col)
	}
	lines, _, _, _ = inputWindow([]rune("a\nb"), 80, 0, 3)
	if len(lines) != 2 {
		t.Fatalf("two-line input = %d lines, want 2", len(lines))
	}
}

func TestInputCursorWithExplicitNewlines(t *testing.T) {
	rs := []rune("a\nb")
	cases := []struct{ cursor, row, col int }{
		{0, 0, 0}, {1, 0, 1}, {2, 1, 0}, {3, 1, 1},
	}
	for _, c := range cases {
		row, col := inputCursorForInput(rs, 80, c.cursor, 2)
		if row != c.row || col != c.col {
			t.Errorf("cursor %d = (%d,%d), want (%d,%d)", c.cursor, row, col, c.row, c.col)
		}
	}
}

func TestEscapeKeyMapsEnhancedCtrlKeys(t *testing.T) {
	cases := []struct {
		seq  string
		want keyKind
	}{
		{"99;5u", keyCtrlC},
		{"99;6u", keyCtrlC},
		{"100;5u", keyCtrlD},
		{"117;5u", keyCtrlU},
		{"108;5u", keyCtrlL},
		{"111;5u", keyCtrlO},
		{"112;5u", keyCtrlP},
		{"116;5u", keyCtrlT},
		{"118;5u", keyCtrlV},
		{"106;5u", keyNewline},
		{"13u", keyEnter},
		{"13;2u", keyNewline},
		{"13;5u", keyNewline},
		{"27u", keyEsc},
		{"27;1u", keyEsc},
		{"27;5;99~", keyCtrlC},
	}
	for _, tc := range cases {
		got, ok := escapeKey(tc.seq)
		if !ok || got != tc.want {
			t.Errorf("escapeKey(%q) = (%v, %v), want (%v, true)", tc.seq, got, ok, tc.want)
		}
	}
}

func TestReadKeysDecodesEnhancedCtrlCAndCtrlD(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString("a\x1b[99;5u\x1b[100;5u\x1b[27u"); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	out := make(chan keyEvent, 8)
	go readKeys(r, out)
	var got []keyKind
	for ev := range out {
		got = append(got, ev.kind)
	}
	_ = r.Close()
	want := []keyKind{keyRune, keyCtrlC, keyCtrlD, keyEsc}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
}

func TestCtrlCIdleQuits(t *testing.T) {
	tui := &tui{width: 80}
	tui.onKey(keyEvent{kind: keyCtrlC})
	if !tui.quit {
		t.Fatal("Ctrl+C while idle should quit")
	}
}

func TestReadKeysMapsLFAndModifiedEnterToNewline(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	input := "a\nb\x1b[13;2u\x1b\r\r"
	if _, err := w.WriteString(input); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	out := make(chan keyEvent, 16)
	go readKeys(r, out)
	var got []keyKind
	for ev := range out {
		got = append(got, ev.kind)
	}
	_ = r.Close()
	want := []keyKind{keyRune, keyNewline, keyRune, keyNewline, keyNewline, keyEnter}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
}
