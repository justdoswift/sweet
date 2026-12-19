package main

import (
	"os"
	"reflect"
	"testing"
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
	if _, err := w.WriteString("a\x1b[99;5u\x1b[100;5u"); err != nil {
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
	want := []keyKind{keyRune, keyCtrlC, keyCtrlD}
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
