package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/justdoswift/sweet/sweet"
)

func TestAutoCompactTriggersAtExactThresholdBeforeSending(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.autoCompactPercent = 70
	tui.contextWindow = 128000
	tui.contextTokens = 89600 // 70% exactly
	tui.contextKnown = true

	submitPromptForTest(tui, "exact threshold")
	if !tui.compacting || len(tui.queued) != 1 || tui.queued[0].text != "exact threshold" {
		t.Fatalf("exact threshold should compact before sending: compacting=%v queued=%+v", tui.compacting, tui.queued)
	}
	waitForCommandType(t, logPath, "compact")
}

func TestAutoCompactTriggersAutomaticallyAfterSettledTurn(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.autoCompactPercent = 70
	tui.contextWindow = 128000
	tui.contextTokens = 90880 // 71%
	tui.contextKnown = true
	tui.busy = true

	tui.onEvent(sweet.Record{Type: "agent_settled", Raw: json.RawMessage(`{"type":"agent_settled","aborted":false}`)})
	if !tui.compacting {
		t.Fatal("context above threshold should compact automatically when the turn settles")
	}
	if tui.busy || len(tui.queued) != 0 || len(tui.history) != 0 {
		t.Fatalf("post-turn compaction should not start a prompt: busy=%v queued=%d history=%d", tui.busy, len(tui.queued), len(tui.history))
	}
	all := allRows(boxRows(tui.frame()), tui.height)
	if !strings.Contains(all, "Context 71% >= threshold 70%") {
		t.Fatalf("post-turn compaction frame missing reason:\n%s", all)
	}
	waitForCommandType(t, logPath, "compact")
	if cmds := promptCommands(t, logPath); len(cmds) != 0 {
		t.Fatalf("post-turn auto-compaction sent a prompt: %+v", cmds)
	}

	tui.onEvent(compactionSuccessRecord())
	if tui.compacting || tui.compactionErr != "" || tui.busy || len(tui.queued) != 0 {
		t.Fatalf("after compaction success compacting=%v err=%q busy=%v queued=%d", tui.compacting, tui.compactionErr, tui.busy, len(tui.queued))
	}
}

func TestAutoCompactSkipsAbortedSettledTurn(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.autoCompactPercent = 70
	tui.contextWindow = 128000
	tui.contextTokens = 122880
	tui.contextKnown = true
	tui.busy = true

	tui.onEvent(sweet.Record{Type: "agent_settled", Raw: json.RawMessage(`{"type":"agent_settled","aborted":true}`)})
	if tui.compacting {
		t.Fatal("aborted turn should not start a background compaction")
	}
	if cmds := readFakeCommands(t, logPath); len(cmds) != 0 {
		t.Fatalf("aborted turn sent commands: %+v", cmds)
	}
}

func TestAutoCompactTriggersWhenThresholdSetBelowCurrentUsage(t *testing.T) {
	t.Setenv("SWEET_INSTALL_ROOT", t.TempDir())
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.autoCompactPercent = 0
	tui.contextWindow = 128000
	tui.contextTokens = 90880 // 71%
	tui.contextKnown = true

	tui.runAutoCompactSlash("70")
	if tui.autoCompactPercent != 70 || loadSettings().AutoCompactPercent != 70 {
		t.Fatalf("threshold live=%d saved=%d, want 70", tui.autoCompactPercent, loadSettings().AutoCompactPercent)
	}
	if !tui.compacting {
		t.Fatal("setting a threshold below the current usage should start compaction immediately")
	}
	waitForCommandType(t, logPath, "compact")
}
