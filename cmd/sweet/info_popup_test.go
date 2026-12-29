package main

import (
	"strings"
	"testing"

	"github.com/justdoswift/sweet/sweet"
)

func TestInfoIconShowsVersionAndAgent(t *testing.T) {
	u := &tui{width: 100, height: 24, model: "m", agentName: "sweet-bolt", contextWindow: 128000, contextTokens: 32000, contextKnown: true}
	rows := boxRows(u.frame())
	bottom := strings.TrimLeft(rows[u.height], " ")
	if !strings.Contains(bottom, "ⓘ") {
		t.Fatalf("bottom border = %q, want the info icon", bottom)
	}
	hit := u.infoHit
	if hit.row != u.height || hit.x2-hit.x1 != 0 {
		t.Fatalf("infoHit = %+v, want a one-cell hit on the bottom border row %d", hit, u.height)
	}
	if got := cellsAt(rows[u.height], hit.x1, hit.x2); got != "ⓘ" {
		t.Fatalf("info hit cells = %q, want ⓘ", got)
	}

	checklistClick(u, hit.x1, hit.row)
	if !u.infoOpen {
		t.Fatal("clicking ⓘ did not open the info popup")
	}
	popup := allRows(boxRows(u.frame()), u.height)
	if !strings.Contains(popup, sweet.Version) {
		t.Fatalf("info popup missing version %q:\n%s", sweet.Version, popup)
	}
	if !strings.Contains(popup, "Sweet-Bolt") {
		t.Fatalf("info popup missing agent Sweet-Bolt:\n%s", popup)
	}

	u.onKey(keyEvent{kind: keyEsc})
	if u.infoOpen {
		t.Fatal("Esc did not close the info popup")
	}

	checklistClick(u, hit.x1, hit.row)
	if !u.infoOpen {
		t.Fatal("second click did not reopen the info popup")
	}
	checklistClick(u, hit.x1, hit.row)
	if u.infoOpen {
		t.Fatal("clicking ⓘ again did not close the info popup")
	}
}

func TestAgentDisplayLabel(t *testing.T) {
	cases := map[string]string{
		"sweet":      "Sweet",
		"sweet-bolt": "Sweet-Bolt",
		"sweet-go":   "Sweet-Go",
		"sweet-pig":  "Sweet-Pig",
	}
	for in, want := range cases {
		if got := agentDisplayLabel(in); got != want {
			t.Errorf("agentDisplayLabel(%q) = %q, want %q", in, got, want)
		}
	}
}
