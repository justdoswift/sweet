package main

import (
	"strings"
	"testing"
)

func newSwitchTui(t *testing.T) *tui {
	t.Helper()
	t.Setenv("GEXI_SOCKET", "")
	t.Setenv("GEXI_PANE", "")
	return &tui{slashCmds: append([]slashCommand(nil), builtinSlashCommands...)}
}

func lastNote(t *tui) string {
	for i := len(t.items) - 1; i >= 0; i-- {
		if t.items[i].kind == itemNote {
			return t.items[i].text
		}
	}
	return ""
}

// /switch is in the palette, so a user can find it by typing the first
// letters of the command.
func TestSwitchIsInThePalette(t *testing.T) {
	u := newSwitchTui(t)
	found := false
	for _, c := range u.slashCommandList() {
		if c.Name == "switch" {
			found = true
			if c.ArgHint != "[app|cli]" {
				t.Fatalf("arg hint = %q", c.ArgHint)
			}
		}
	}
	if !found {
		t.Fatal("switch missing from the palette")
	}
}

// Outside Gexi there is no window to switch into: nothing quits.
func TestSwitchAppOutsideGexi(t *testing.T) {
	u := newSwitchTui(t)
	u.runSwitchSlash("app")
	if u.quit {
		t.Fatal("quit outside a Gexi window")
	}
	if note := lastNote(u); !strings.Contains(note, "Gexi") {
		t.Fatalf("note = %q", note)
	}
}

// /switch cli is where Sweet already is: it says so and stays.
func TestSwitchCliStays(t *testing.T) {
	u := newSwitchTui(t)
	u.runSwitchSlash("cli")
	if u.quit {
		t.Fatal("quit on /switch cli")
	}
	if note := lastNote(u); !strings.Contains(note, "CLI") {
		t.Fatalf("note = %q", note)
	}
}

// An unknown carrier names both.
func TestSwitchUnknownCarrier(t *testing.T) {
	u := newSwitchTui(t)
	u.runSwitchSlash("web")
	if note := lastNote(u); !strings.Contains(note, "/switch app") || !strings.Contains(note, "/switch cli") {
		t.Fatalf("note = %q", note)
	}
}

// A busy turn is not moved mid-flight.
func TestSwitchAppWaitsForTurn(t *testing.T) {
	u := newSwitchTui(t)
	t.Setenv("GEXI_SOCKET", "/nonexistent/socket")
	t.Setenv("GEXI_PANE", "p1")
	u.busy = true
	u.runSwitchSlash("app")
	if u.quit {
		t.Fatal("quit while a turn was running")
	}
	if note := lastNote(u); !strings.Contains(note, "结束") {
		t.Fatalf("note = %q", note)
	}
}
