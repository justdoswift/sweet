package main

import (
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

// A runtime may answer the compact RPC without emitting compaction_end (sweet-go
// did not mirror pi's events). The successful response alone must clear the
// loading state and release the prompts queued behind it, or the composer stays
// on "正在压缩" forever.
func TestCompactResponseClearsLoadingAndDrainsQueue(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.compacting = true
	tui.compactionStarted = time.Now()
	tui.compactionEventSeen = false
	tui.queued = []queuedPrompt{{text: "after compaction", shown: "after compaction"}}

	tui.onResponse(cmdResult{kind: "slash:compact", resp: sweet.Record{Success: true, Data: []byte(`{"tokensBefore":230421}`)}})

	if tui.compacting {
		t.Fatal("successful compact response should clear the loading state")
	}
	if !tui.compactionStarted.IsZero() {
		t.Fatalf("compactionStarted = %v, want zero", tui.compactionStarted)
	}
	if bottom := boxRows(tui.frame())[tui.height]; strings.Contains(bottom, "正在压缩") {
		t.Fatalf("bottom border still shows compaction: %q", bottom)
	}
	if len(tui.queued) != 0 {
		t.Fatalf("queued = %+v, want the queued prompt released", tui.queued)
	}
	waitPromptResponse(t, tui, "prompt")
	if cmds := promptCommands(t, logPath); len(cmds) != 1 || cmds[0]["message"] != "after compaction" {
		t.Fatalf("prompts after compaction = %+v, want queued prompt sent", cmds)
	}
}
