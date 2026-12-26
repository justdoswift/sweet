package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/justdoswift/sweet/sweet"
)

// settings holds Sweet's persistent TUI preferences. The zero value is the
// default experience: tool-call summary rows stay hidden until /tools turns
// them on.
type settings struct {
	ShowTools bool `json:"showTools"`
	// AutoCompactPercent is the context-usage threshold checked after a
	// settled turn and before a message is submitted. Zero disables automatic
	// compaction.
	AutoCompactPercent int `json:"autoCompactPercent,omitempty"`
}

// settingsPath is settings.json beside Sweet's versions and logs. It follows
// SWEET_INSTALL_ROOT so tests can point it at a temporary directory.
func settingsPath() (string, error) {
	root, err := sweet.DefaultInstallRoot()
	if err != nil || root == "" {
		return "", err
	}
	return filepath.Join(root, "settings.json"), nil
}

// loadSettings reads Sweet's saved preferences. A missing or unreadable file
// falls back to the defaults instead of blocking startup.
func loadSettings() settings {
	path, err := settingsPath()
	if err != nil || path == "" {
		return settings{}
	}
	return loadSettingsFrom(path)
}

func loadSettingsFrom(path string) settings {
	var s settings
	data, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	if json.Unmarshal(data, &s) != nil {
		return settings{}
	}
	if s.AutoCompactPercent < 1 || s.AutoCompactPercent > 99 {
		s.AutoCompactPercent = 0
	}
	return s
}

// refreshSettingsFile notices edits made outside this process, such as the
// threshold changed from Gexi's Agent settings. The new threshold takes effect
// before the next submitted prompt; no compaction starts in the background.
func (t *tui) refreshSettingsFile() bool {
	path, err := settingsPath()
	if err != nil || path == "" {
		return false
	}
	prefs := loadSettingsFrom(path)
	if prefs.AutoCompactPercent == t.autoCompactPercent {
		return false
	}
	t.autoCompactPercent = prefs.AutoCompactPercent
	return true
}

// saveCurrentSettings persists the live TUI preferences without dropping any
// fields owned by another setting.
func (t *tui) saveCurrentSettings() error {
	return saveSettings(settings{ShowTools: t.showTools, AutoCompactPercent: t.autoCompactPercent})
}

// saveSettings writes Sweet's preferences, creating the install root if this
// is the first setting the user has changed.
func saveSettings(s settings) error {
	path, err := settingsPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o600)
}
