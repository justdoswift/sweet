package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSlashAbsolutePathIsAPrompt covers pasting or dragging an absolute file
// path into the composer: it starts with "/" but must reach Pi as a prompt,
// not be rejected as a slash command.
func TestSlashAbsolutePathIsAPrompt(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "上海停车2026年12月开票失败明细.xlsx")
	if err := os.WriteFile(existing, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{
		existing,
		existing + " 帮我看一下这个表的开票失败明细",
		filepath.Join(dir, "不存在 的文件.xlsx"),
		"/Users/gepeng/Desktop/上海停车2026年12月开票失败明细.xlsx",
	} {
		tui := &tui{responses: make(chan cmdResult, 4)}
		tui.input = []rune(text)
		tui.cursor = len(tui.input)
		if tui.handleSlashSubmit(text) {
			t.Fatalf("%q was treated as a slash command", text)
		}
		if got := string(tui.input); got != text {
			t.Fatalf("path prompt input changed: %q -> %q", text, got)
		}
		if len(tui.items) != 0 {
			t.Fatalf("path prompt %q added items: %+v", text, tui.items)
		}
	}
}

// TestSlashUnknownInputIsOrdinaryText: anything starting with "/" that is not
// a recognized command goes to Pi unchanged, including typo-looking input.
func TestSlashUnknownInputIsOrdinaryText(t *testing.T) {
	for _, text := range []string{"/zzz", "/stats/extra", "/not-a-command arg"} {
		tui := &tui{responses: make(chan cmdResult, 4)}
		tui.input = []rune(text)
		tui.cursor = len(tui.input)
		if tui.handleSlashSubmit(text) {
			t.Fatalf("%q should be treated as ordinary text", text)
		}
		if got := string(tui.input); got != text {
			t.Fatalf("ordinary slash text changed: %q -> %q", text, got)
		}
		if len(tui.items) != 0 {
			t.Fatalf("ordinary slash text %q added items: %+v", text, tui.items)
		}
	}
}
