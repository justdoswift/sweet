package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A compacted session still has its earlier turns in the file; restoring only
// Pi's get_messages dropped them, so scrolling up stopped at the compaction.
func TestSessionFileHistoryIncludesPreCompactionTurns(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "2026-12-25T08-22-30-971Z_s1.jsonl")
	lines := []string{
		`{"type":"session","version":3,"id":"s1","timestamp":"2026-12-25T08:22:30.971Z","cwd":"/tmp"}`,
		`{"type":"message","id":"a1","parentId":null,"timestamp":"2026-12-25T08:22:31.000Z","message":{"role":"user","content":"old question"}}`,
		`{"type":"message","id":"a2","parentId":"a1","timestamp":"2026-12-25T08:22:32.000Z","message":{"role":"assistant","content":[{"type":"text","text":"old answer"}],"stopReason":"stop"}}`,
		`{"type":"compaction","id":"c1","parentId":"a2","timestamp":"2026-12-25T08:22:33.000Z","summary":"folded"}`,
		`{"type":"message","id":"a3","parentId":"c1","timestamp":"2026-12-25T08:22:34.000Z","message":{"role":"user","content":"new question"}}`,
		`{"type":"message","id":"a4","parentId":"a3","timestamp":"2026-12-25T08:22:35.000Z","message":{"role":"assistant","content":[{"type":"text","text":"new answer"}],"stopReason":"stop"}}`,
		// A branch off the active leaf must not be replayed.
		`{"type":"message","id":"b1","parentId":"a1","timestamp":"2026-12-25T08:22:36.000Z","message":{"role":"user","content":"abandoned branch"}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	history := sessionFileHistory(path, "a4")
	var texts []string
	for _, raw := range history {
		var m struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		text, _, _ := sessionTreeParts(m.Content)
		texts = append(texts, m.Role+":"+text)
	}
	joined := strings.Join(texts, "|")
	for _, want := range []string{"old question", "old answer", "new question", "new answer"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("history missing %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, "abandoned branch") {
		t.Fatalf("history included a branch off the active leaf: %s", joined)
	}
	if !strings.Contains(joined, "note:") {
		t.Fatalf("history missing the compaction note: %s", joined)
	}
}

func TestRestoreHistoryShowsCompactionNote(t *testing.T) {
	view := &tui{width: 80, height: 12, model: "m"}
	view.restoreHistory([]json.RawMessage{
		json.RawMessage(`{"role":"user","content":"before"}`),
		json.RawMessage(`{"role":"note","content":"上下文已压缩，之前的记录仍可查看"}`),
		json.RawMessage(`{"role":"user","content":"after"}`),
	})
	if len(view.items) != 3 || view.items[1].kind != itemNote {
		t.Fatalf("items = %+v, want a note between the two user turns", view.items)
	}
}

func TestResumeLauncherMatchesRuntime(t *testing.T) {
	cases := []struct {
		name string
		pi   string
		want string
	}{
		{"plain", "", "sweet"},
		{"pig", "/Users/me/.local/share/sweet-pig/bin/pig-sweet", "sweet-pig"},
		{"go", "/Users/me/.local/share/sweet-go/bin/sweet-go", "sweet-go"},
		{"bolt", "/Users/me/.local/share/sweet-bolt/pi-bolt/pi", "sweet-bolt"},
		{"blood", "/Users/me/.local/share/sweet-blood/pi-blood/pi-blood", "sweet-blood"},
		{"blood harness", "/Users/me/.local/share/sweet-blood/bin/pi-blood-harness", "sweet-blood"},
	}
	for _, c := range cases {
		t.Setenv("SWEET_PI", c.pi)
		if got := resumeLauncher(); got != c.want {
			t.Errorf("%s: resumeLauncher() = %q, want %q", c.name, got, c.want)
		}
	}
}
