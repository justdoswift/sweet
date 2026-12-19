package main

import (
	"os"
	"strings"
	"testing"
)

func TestSettingsDefaultHiddenAndRoundTrip(t *testing.T) {
	t.Setenv("SWEET_INSTALL_ROOT", t.TempDir())

	if got := loadSettings(); got.ShowTools {
		t.Fatal("tool summaries should be hidden by default")
	}
	if err := saveSettings(settings{ShowTools: true}); err != nil {
		t.Fatalf("saveSettings: %v", err)
	}
	if got := loadSettings(); !got.ShowTools {
		t.Fatal("saved showTools=true was not loaded")
	}
	path, err := settingsPath()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, os.Getenv("SWEET_INSTALL_ROOT")) {
		t.Fatalf("settings path %q escaped the temp install root", path)
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadSettings(); got.ShowTools {
		t.Fatal("a corrupt settings file should fall back to hidden")
	}
}

func TestToolSummariesHiddenByDefaultAndShownWhenEnabled(t *testing.T) {
	tools := []toolCall{{name: "bash", ops: []toolOp{{name: "bash"}}}}
	tui := &tui{
		width: 80, height: 20, model: "test-model",
		items: []item{
			{kind: itemUser, text: "hello there"},
			{kind: itemToolGroup, tools: tools},
			{kind: itemAssistant, text: "all done"},
		},
	}
	plain := func() string {
		rows := frameSegments(tui.frame())
		var parts []string
		for _, segs := range rows {
			parts = append(parts, strings.Join(segs, ""))
		}
		return strings.Join(parts, "\n")
	}

	hidden := plain()
	if strings.Contains(hidden, "Ran 1 command") {
		t.Fatalf("tool summary should be hidden by default:\n%s", hidden)
	}
	if !strings.Contains(hidden, "hello there") || !strings.Contains(hidden, "all done") {
		t.Fatalf("conversation text should remain visible:\n%s", hidden)
	}

	tui.showTools = true
	shown := plain()
	if !strings.Contains(shown, "Ran 1 command") {
		t.Fatalf("turning showTools on should bring the summary back:\n%s", shown)
	}
}

func TestSlashToolsTogglesAndPersists(t *testing.T) {
	t.Setenv("SWEET_INSTALL_ROOT", t.TempDir())
	ui := &tui{responses: make(chan cmdResult, 4)}
	run := func(text string) {
		ui.input = []rune(text)
		ui.cursor = len(ui.input)
		ui.submit()
	}

	run("/tools")
	if !ui.showTools || !loadSettings().ShowTools {
		t.Fatal("/tools should show summaries and save the preference")
	}
	run("/tools")
	if ui.showTools || loadSettings().ShowTools {
		t.Fatal("/tools again should hide summaries and save the preference")
	}
	run("/tools on")
	if !ui.showTools || !loadSettings().ShowTools {
		t.Fatal("/tools on should show summaries and save the preference")
	}
	run("/tools off")
	if ui.showTools || loadSettings().ShowTools {
		t.Fatal("/tools off should hide summaries and save the preference")
	}

	ui.items = nil
	run("/tools maybe")
	if ui.showTools || loadSettings().ShowTools {
		t.Fatal("an invalid argument should leave the setting unchanged")
	}
	if len(ui.items) != 1 || !strings.Contains(ui.items[0].text, "Usage: /tools") {
		t.Fatalf("invalid argument note = %+v", ui.items)
	}
}
