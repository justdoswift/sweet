package main

import "testing"

func TestAutoCompactThresholdRefreshesFromSettingsFile(t *testing.T) {
	t.Setenv("SWEET_INSTALL_ROOT", t.TempDir())
	if err := saveSettings(settings{AutoCompactPercent: 60}); err != nil {
		t.Fatalf("saveSettings: %v", err)
	}
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.autoCompactPercent = 0
	tui.contextWindow = 128000
	tui.contextTokens = 89600 // 70%
	tui.contextKnown = true

	if !tui.refreshSettingsFile() {
		t.Fatal("threshold change from settings.json was not noticed")
	}
	if tui.autoCompactPercent != 60 {
		t.Fatalf("autoCompactPercent = %d, want 60", tui.autoCompactPercent)
	}
	if !tui.compacting {
		t.Fatal("refresh should start compaction when usage already meets the new threshold")
	}
	waitForCommandType(t, logPath, "compact")
	if tui.refreshSettingsFile() {
		t.Fatal("unchanged settings.json should not report a change")
	}
}
