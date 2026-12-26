package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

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

func TestAutoCompactDefersUntilNextPromptAfterSettledTurn(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.autoCompactPercent = 70
	tui.contextWindow = 128000
	tui.contextTokens = 90880 // 71%
	tui.contextKnown = true
	tui.busy = true

	tui.onEvent(sweet.Record{Type: "agent_settled", Raw: json.RawMessage(`{"type":"agent_settled","aborted":false}`)})
	if tui.compacting {
		t.Fatal("settled turn must not start a background compaction")
	}
	if tui.busy || len(tui.queued) != 0 || len(tui.history) != 0 {
		t.Fatalf("settled turn state busy=%v queued=%d history=%d", tui.busy, len(tui.queued), len(tui.history))
	}
	if cmds := readFakeCommands(t, logPath); len(cmds) != 0 {
		t.Fatalf("settled turn sent commands: %+v", cmds)
	}

	// The next submitted prompt compacts first, then sends once compaction succeeds.
	submitPromptForTest(tui, "next prompt")
	if !tui.compacting || len(tui.queued) != 1 || tui.queued[0].text != "next prompt" {
		t.Fatalf("next prompt should compact before sending: compacting=%v queued=%+v", tui.compacting, tui.queued)
	}
	waitForCommandType(t, logPath, "compact")
	if cmds := promptCommands(t, logPath); len(cmds) != 0 {
		t.Fatalf("prompt sent before compaction finished: %+v", cmds)
	}
	all := allRows(boxRows(tui.frame()), tui.height)
	if !strings.Contains(all, "自动压缩：上下文 71%，阈值 70%") {
		t.Fatalf("pre-prompt compaction frame missing reason:\n%s", all)
	}
	tui.onEvent(compactionSuccessRecord())
	deadline := time.After(2 * time.Second)
	gotPrompt := false
	for !gotPrompt {
		select {
		case r := <-tui.responses:
			if r.kind == "prompt" {
				if r.err != nil || !r.resp.Success {
					t.Fatalf("prompt response = %+v", r)
				}
				gotPrompt = true
				continue
			}
			tui.onResponse(r)
		case <-deadline:
			t.Fatal("timed out waiting for prompt response after pre-prompt compaction")
		}
	}
	if cmds := promptCommands(t, logPath); len(cmds) != 1 || cmds[0]["message"] != "next prompt" {
		t.Fatalf("prompts after pre-prompt compaction = %+v, want next prompt", cmds)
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

func TestAutoCompactWaitsForNextPromptWhenThresholdSetBelowCurrentUsage(t *testing.T) {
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
	if tui.compacting {
		t.Fatal("setting a threshold below the current usage must not start a background compaction")
	}
	if cmds := readFakeCommands(t, logPath); len(cmds) != 0 {
		t.Fatalf("setting threshold sent commands: %+v", cmds)
	}

	submitPromptForTest(tui, "after threshold")
	if !tui.compacting || len(tui.queued) != 1 {
		t.Fatalf("next prompt should compact: compacting=%v queued=%+v", tui.compacting, tui.queued)
	}
	waitForCommandType(t, logPath, "compact")
}
