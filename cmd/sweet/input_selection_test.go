package main

import "testing"

func TestCtrlASelectAllThenDelete(t *testing.T) {
	tui := &tui{width: 80}
	tui.insertText("first line\nsecond line")
	tui.onKey(keyEvent{kind: keyCtrlA})
	if s, e, ok := tui.inputSelection(); !ok || s != 0 || e != len(tui.input) {
		t.Fatalf("Ctrl+A selection = (%d,%d,%v), want (0,%d,true)", s, e, ok, len(tui.input))
	}
	tui.onKey(keyEvent{kind: keyBackspace})
	if len(tui.input) != 0 || tui.cursor != 0 || tui.inputSelecting {
		t.Fatalf("after delete: input=%q cursor=%d selecting=%v", string(tui.input), tui.cursor, tui.inputSelecting)
	}
}

func TestShiftSelectAndReplaceOrDelete(t *testing.T) {
	for _, mode := range []string{"delete", "replace", "paste"} {
		tui := &tui{width: 80}
		tui.insertText("hello world")
		for i := 0; i < 5; i++ {
			tui.onKey(keyEvent{kind: keyLeft, shift: true})
		}
		if s, e, ok := tui.inputSelection(); !ok || s != 6 || e != 11 {
			t.Fatalf("%s: selection = (%d,%d,%v), want (6,11,true)", mode, s, e, ok)
		}
		switch mode {
		case "delete":
			tui.onKey(keyEvent{kind: keyBackspace})
			if got := string(tui.input); got != "hello " {
				t.Fatalf("delete: input = %q, want %q", got, "hello ")
			}
		case "replace":
			tui.onKey(keyEvent{kind: keyRune, r: 'X'})
			if got := string(tui.input); got != "hello X" || tui.cursor != 7 {
				t.Fatalf("replace: input = %q cursor = %d", got, tui.cursor)
			}
		case "paste":
			tui.insertText("there")
			if got := string(tui.input); got != "hello there" {
				t.Fatalf("paste: input = %q, want %q", got, "hello there")
			}
		}
	}
}

func TestShiftHomeEndAndEsc(t *testing.T) {
	tui := &tui{width: 80}
	tui.insertText("abcdef")
	tui.onKey(keyEvent{kind: keyHome, shift: true})
	if s, e, ok := tui.inputSelection(); !ok || s != 0 || e != 6 {
		t.Fatalf("Shift+Home selection = (%d,%d,%v), want (0,6,true)", s, e, ok)
	}
	tui.onKey(keyEvent{kind: keyEsc})
	if tui.inputSelecting {
		t.Fatal("Esc did not clear input selection")
	}
	tui.onKey(keyEvent{kind: keyEnd})
	tui.onKey(keyEvent{kind: keyLeft, shift: true})
	tui.onKey(keyEvent{kind: keyDelete})
	if got := string(tui.input); got != "abcde" {
		t.Fatalf("Delete selection = %q, want abcde", got)
	}
}

func TestInputMouseDragSelectsAndDeletes(t *testing.T) {
	tui := &tui{width: 80, height: 20, model: "M"}
	tui.insertText("abcde")
	tui.buildFrame()
	top, left := tui.inputHitTop, tui.inputHitLeft
	tui.onMouse(keyEvent{kind: keyMouse, button: 0, x: left, y: top})
	tui.onMouse(keyEvent{kind: keyMouse, button: 32, x: left + 4, y: top})
	if s, e, ok := tui.inputSelection(); !ok || s != 0 || e != 4 {
		t.Fatalf("drag selection = (%d,%d,%v), want (0,4,true)", s, e, ok)
	}
	tui.onMouse(keyEvent{kind: keyMouse, button: 0, x: left + 4, y: top, release: true})
	tui.onKey(keyEvent{kind: keyBackspace})
	if got := string(tui.input); got != "e" {
		t.Fatalf("drag delete = %q, want e", got)
	}
}

func TestEscapeShiftModifier(t *testing.T) {
	cases := map[string]bool{"1;2D": true, "1;2H": true, "1;6C": true, "1;5C": false, "1;1A": false}
	for seq, want := range cases {
		if got := escapeShift(seq); got != want {
			t.Errorf("escapeShift(%q) = %v, want %v", seq, got, want)
		}
	}
}
