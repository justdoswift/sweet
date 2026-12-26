package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

func newCompactionFakePi(t *testing.T) (*sweet.Client, string) {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "commands.jsonl")
	script := filepath.Join(dir, "fake-pi")
	src := "#!/usr/bin/env python3\n" +
		"import os, sys, json\n" +
		"log = os.environ['FAKE_PI_LOG']\n" +
		"for line in sys.stdin:\n" +
		"    try:\n" +
		"        cmd = json.loads(line)\n" +
		"    except Exception:\n" +
		"        continue\n" +
		"    with open(log, 'a', encoding='utf-8') as f:\n" +
		"        f.write(json.dumps(cmd) + '\\n')\n" +
		"    kind = cmd.get('type')\n" +
		"    if kind in ('prompt', 'steer', 'abort', 'compact', 'new_session'):\n" +
		"        data = {'disposition': 'started'} if kind in ('prompt', 'steer') else {}\n" +
		"        print(json.dumps({'type': 'response', 'id': cmd.get('id'), 'command': kind, 'success': True, 'data': data}), flush=True)\n"
	if err := os.WriteFile(script, []byte(src), 0o755); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "FAKE_PI_LOG="+logPath)
	client, err := sweet.Start(sweet.Config{Pi: script, Dir: dir, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, logPath
}

func readFakeCommands(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var cmds []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var cmd map[string]any
		if err := json.Unmarshal([]byte(line), &cmd); err != nil {
			t.Fatalf("fake pi command line %q: %v", line, err)
		}
		cmds = append(cmds, cmd)
	}
	return cmds
}

func promptCommands(t *testing.T, path string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, cmd := range readFakeCommands(t, path) {
		switch cmd["type"] {
		case "prompt", "steer":
			out = append(out, cmd)
		}
	}
	return out
}

func newCompactionTUI(client *sweet.Client) *tui {
	return &tui{
		client: client, responses: make(chan cmdResult, 8),
		width: 100, height: 24, model: "m",
		contextWindow: 128000, contextTokens: 64000, contextKnown: true,
	}
}

func compactionStartRecord() sweet.Record {
	return sweet.Record{Type: "compaction_start", Raw: json.RawMessage(`{"type":"compaction_start","reason":"manual"}`)}
}

func compactionSuccessRecord() sweet.Record {
	return sweet.Record{Type: "compaction_end", Raw: json.RawMessage(`{"type":"compaction_end","reason":"manual","result":{"summary":"compacted"},"aborted":false,"willRetry":false}`)}
}

func compactionFailureRecord() sweet.Record {
	return sweet.Record{Type: "compaction_end", Raw: json.RawMessage(`{"type":"compaction_end","reason":"manual","aborted":false,"willRetry":false,"errorMessage":"Compaction failed: summarizer unavailable"}`)}
}

func compactionAlreadyCompactedRecord() sweet.Record {
	return sweet.Record{Type: "compaction_end", Raw: json.RawMessage(`{"type":"compaction_end","reason":"manual","aborted":false,"willRetry":false,"errorMessage":"Compaction failed: Already compacted"}`)}
}

func compactionNothingToCompactRecord() sweet.Record {
	return sweet.Record{Type: "compaction_end", Raw: json.RawMessage(`{"type":"compaction_end","reason":"manual","aborted":false,"willRetry":false,"errorMessage":"Compaction failed: Nothing to compact (session too small)"}`)}
}

func compactionCancelRecord() sweet.Record {
	return sweet.Record{Type: "compaction_end", Raw: json.RawMessage(`{"type":"compaction_end","reason":"manual","aborted":true,"willRetry":false,"errorMessage":"Request was aborted."}`)}
}

func submitPromptForTest(tui *tui, text string) {
	tui.input = []rune(text)
	tui.cursor = len(tui.input)
	tui.submit()
}

func userItemTexts(items []item) []string {
	var out []string
	for _, it := range items {
		if it.kind == itemUser {
			out = append(out, it.text)
		}
	}
	return out
}

func TestCompactionShowsLoadingAndQueuesInput(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	now := time.Unix(1000, 0)
	tui := newCompactionTUI(client)
	tui.now = func() time.Time { return now }

	if bottom := boxRows(tui.frame())[tui.height]; !strings.Contains(bottom, "50% · --") {
		t.Fatalf("precondition bottom = %q, want 50%% · --", bottom)
	}
	tui.onEvent(compactionStartRecord())
	if !tui.compacting {
		t.Fatal("compaction_start should enter compacting state")
	}
	bottom := boxRows(tui.frame())[tui.height]
	if !strings.Contains(bottom, "✻ 正在压缩") || strings.Contains(bottom, "Context") {
		t.Fatalf("compacting bottom = %q, want loading instead of Context", bottom)
	}
	now = now.Add(5 * time.Second)
	bottom = boxRows(tui.frame())[tui.height]
	if !strings.Contains(bottom, "✻ 正在压缩 · 5秒") {
		t.Fatalf("compacting bottom after 5秒 = %q, want elapsed time", bottom)
	}

	tui.input = []rune("follow up")
	tui.cursor = len(tui.input)
	tui.images = []sweet.Image{{Type: "image", Data: "abc", MimeType: "image/png"}}
	tui.submit()
	if len(tui.queued) != 1 {
		t.Fatalf("queued = %+v, want 1 pending prompt", tui.queued)
	}
	if got := tui.queued[0]; got.text != "follow up" || len(got.images) != 1 || got.images[0].Data != "abc" {
		t.Fatalf("queued prompt = %+v, want text and image preserved", got)
	}
	if tui.busy || len(tui.input) != 0 || len(tui.images) != 0 || len(tui.history) != 0 || len(tui.items) != 0 {
		t.Fatalf("queued submit mutated live state: busy=%v input=%q images=%d history=%d items=%d", tui.busy, string(tui.input), len(tui.images), len(tui.history), len(tui.items))
	}
	select {
	case r := <-tui.responses:
		t.Fatalf("queued prompt was sent during compaction: %+v", r)
	default:
	}
	if cmds := promptCommands(t, logPath); len(cmds) != 0 {
		t.Fatalf("prompt commands during compaction = %+v, want none", cmds)
	}
	all := allRows(boxRows(tui.frame()), tui.height)
	if !strings.Contains(all, "待发 1 条 · 压缩完成后发送") || !strings.Contains(all, "follow up") || !strings.Contains(all, "Esc 撤回") {
		t.Fatalf("queued composer missing pending state or preview:\n%s", all)
	}

	tui.onEvent(compactionSuccessRecord())
	if tui.compacting || tui.compactionErr != "" {
		t.Fatalf("after success compacting=%v err=%q", tui.compacting, tui.compactionErr)
	}
	if len(tui.queued) != 0 || !tui.busy {
		t.Fatalf("after success queued=%d busy=%v, want drained and sending", len(tui.queued), tui.busy)
	}
	waitPromptResponse(t, tui, "prompt")
	if len(tui.history) != 1 || tui.history[0] != "follow up" {
		t.Fatalf("history after drain = %+v", tui.history)
	}
	cmds := promptCommands(t, logPath)
	if len(cmds) != 1 || cmds[0]["message"] != "follow up" {
		t.Fatalf("prompt commands after success = %+v, want follow up", cmds)
	}
	images, _ := cmds[0]["images"].([]any)
	if len(images) != 1 {
		t.Fatalf("sent images = %#v, want preserved image attachment", cmds[0]["images"])
	}
	if users := userItemTexts(tui.items); len(users) != 1 || !strings.Contains(users[0], "follow up") {
		t.Fatalf("user transcript items = %+v, want drained prompt shown once", users)
	}
	if bottom := boxRows(tui.frame())[tui.height]; strings.Contains(bottom, "正在压缩") {
		t.Fatalf("loading survived compaction end: %q", bottom)
	}
}

func TestCompactionSuccessDrainsQueuedPromptsFIFO(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.onEvent(compactionStartRecord())
	submitPromptForTest(tui, "first")
	submitPromptForTest(tui, "second")
	if len(tui.queued) != 2 {
		t.Fatalf("queued = %d, want 2", len(tui.queued))
	}
	if cmds := promptCommands(t, logPath); len(cmds) != 0 {
		t.Fatalf("prompt commands before success = %+v, want none", cmds)
	}
	all := allRows(boxRows(tui.frame()), tui.height)
	for _, want := range []string{"待发 2 条", "first", "second"} {
		if !strings.Contains(all, want) {
			t.Fatalf("queued composer missing %q:\n%s", want, all)
		}
	}

	tui.onEvent(compactionSuccessRecord())
	waitPromptResponse(t, tui, "prompt")
	if len(tui.queued) != 1 || tui.queued[0].text != "second" {
		t.Fatalf("remaining queue = %+v, want only second", tui.queued)
	}
	if !tui.busy {
		t.Fatal("first drained prompt should make the TUI busy")
	}
	cmds := promptCommands(t, logPath)
	if len(cmds) != 1 || cmds[0]["message"] != "first" || cmds[0]["type"] != "prompt" {
		t.Fatalf("commands after first send = %+v, want only prompt first", cmds)
	}
	if users := userItemTexts(tui.items); len(users) != 1 || users[0] != "first" {
		t.Fatalf("user items before settle = %+v, want only first", users)
	}

	tui.onEvent(sweet.Record{Type: "agent_settled", Raw: json.RawMessage(`{"type":"agent_settled","aborted":false}`)})
	waitPromptResponse(t, tui, "prompt")
	if len(tui.queued) != 0 || !tui.busy {
		t.Fatalf("after settle queued=%d busy=%v, want second sending", len(tui.queued), tui.busy)
	}
	cmds = promptCommands(t, logPath)
	if len(cmds) != 2 || cmds[0]["message"] != "first" || cmds[1]["message"] != "second" {
		t.Fatalf("prompt order = %+v, want first then second", cmds)
	}
	if cmds[0]["type"] != "prompt" || cmds[1]["type"] != "prompt" {
		t.Fatalf("drained command types = %v/%v, want both prompt", cmds[0]["type"], cmds[1]["type"])
	}
	if users := userItemTexts(tui.items); len(users) != 2 || users[0] != "first" || users[1] != "second" {
		t.Fatalf("user items after settle = %+v, want first then second", users)
	}
}

func TestCompactionFailureKeepsQueuePausedAndEscWithdraws(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.onEvent(compactionStartRecord())
	submitPromptForTest(tui, "keep me")
	tui.onEvent(compactionFailureRecord())

	if tui.compacting || tui.compactionErr != "Compaction failed: summarizer unavailable" || tui.compactionAborted {
		t.Fatalf("failure state compacting=%v err=%q aborted=%v", tui.compacting, tui.compactionErr, tui.compactionAborted)
	}
	if len(tui.queued) != 1 || tui.queued[0].text != "keep me" {
		t.Fatalf("queued after failure = %+v, want keep me paused", tui.queued)
	}
	if tui.busy {
		t.Fatal("failed compaction must not auto-send queued prompt")
	}
	select {
	case r := <-tui.responses:
		t.Fatalf("queued prompt sent after failure: %+v", r)
	default:
	}
	if cmds := promptCommands(t, logPath); len(cmds) != 0 {
		t.Fatalf("prompt commands after failure = %+v, want none", cmds)
	}
	rows := boxRows(tui.frame())
	bottom := rows[tui.height]
	if !strings.Contains(bottom, "压缩失败") || strings.Contains(bottom, "正在压缩") {
		t.Fatalf("failure bottom = %q, want 压缩失败", bottom)
	}
	all := allRows(rows, tui.height)
	if !strings.Contains(all, "待发 1 条 · 等待重试压缩") || !strings.Contains(all, "keep me") {
		t.Fatalf("failure composer missing paused queue:\n%s", all)
	}
	foundReason := false
	for _, it := range tui.items {
		if it.kind == itemNote && strings.Contains(it.text, "压缩失败：summarizer unavailable") {
			foundReason = true
		}
	}
	if !foundReason {
		t.Fatalf("failure reason note missing: %+v", tui.items)
	}

	tui.input = []rune("second pending")
	tui.cursor = len(tui.input)
	tui.images = []sweet.Image{{Type: "image", Data: "payload", MimeType: "image/png"}}
	tui.submit()
	if len(tui.queued) != 2 {
		t.Fatalf("queued after new submit during failure = %d, want 2 (must not bypass paused queue)", len(tui.queued))
	}
	all = allRows(boxRows(tui.frame()), tui.height)
	if !strings.Contains(all, "待发 2 条 · 等待重试压缩") {
		t.Fatalf("failure composer missing 2 pending count:\n%s", all)
	}

	tui.onKey(keyEvent{kind: keyEsc})
	if len(tui.queued) != 1 || tui.queued[0].text != "keep me" {
		t.Fatalf("after Esc queued = %+v, want only first", tui.queued)
	}
	if got := string(tui.input); got != "second pending" || tui.cursor != len(tui.input) {
		t.Fatalf("Esc restore input=%q cursor=%d, want text and cursor", got, tui.cursor)
	}
	if len(tui.images) != 1 || tui.images[0].Data != "payload" {
		t.Fatalf("Esc restore images = %+v, want original image", tui.images)
	}
	tui.onKey(keyEvent{kind: keyEsc})
	if len(tui.queued) != 1 || string(tui.input) != "second pending" || len(tui.images) != 1 {
		t.Fatalf("Esc with non-empty composer must not withdraw: queued=%+v input=%q images=%d", tui.queued, string(tui.input), len(tui.images))
	}

	tui.input, tui.cursor, tui.images = nil, 0, nil
	tui.onEvent(compactionStartRecord())
	if !tui.compacting || tui.compactionErr != "" || tui.compactionAborted {
		t.Fatalf("retry start state compacting=%v err=%q aborted=%v", tui.compacting, tui.compactionErr, tui.compactionAborted)
	}
	tui.onEvent(compactionSuccessRecord())
	waitPromptResponse(t, tui, "prompt")
	if len(tui.queued) != 0 {
		t.Fatalf("queued after retry success = %+v, want drained", tui.queued)
	}
	cmds := promptCommands(t, logPath)
	if len(cmds) != 1 || cmds[0]["message"] != "keep me" {
		t.Fatalf("commands after retry success = %+v, want keep me", cmds)
	}
}

func TestCompactionCancelShowsStatusAndCtrlCAborts(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.onEvent(compactionStartRecord())
	submitPromptForTest(tui, "after cancel")
	tui.onEvent(compactionCancelRecord())

	if tui.compacting || tui.compactionErr == "" || !tui.compactionAborted {
		t.Fatalf("cancel state compacting=%v err=%q aborted=%v", tui.compacting, tui.compactionErr, tui.compactionAborted)
	}
	bottom := boxRows(tui.frame())[tui.height]
	if !strings.Contains(bottom, "压缩已取消") || strings.Contains(bottom, "压缩失败") {
		t.Fatalf("cancel bottom = %q, want 压缩已取消", bottom)
	}
	if len(tui.queued) != 1 || tui.busy {
		t.Fatalf("cancel queued=%d busy=%v, want paused without sending", len(tui.queued), tui.busy)
	}
	if cmds := promptCommands(t, logPath); len(cmds) != 0 {
		t.Fatalf("prompt commands after cancel = %+v, want none", cmds)
	}
	found := false
	for _, it := range tui.items {
		if it.kind == itemNote && strings.Contains(it.text, "压缩已取消：Request was aborted.") {
			found = true
		}
	}
	if !found {
		t.Fatalf("cancel note missing: %+v", tui.items)
	}

	// Ctrl+C while compacting must abort rather than quit the TUI.
	tui.onEvent(compactionStartRecord())
	tui.onKey(keyEvent{kind: keyCtrlC})
	if tui.quit {
		t.Fatal("Ctrl+C during compaction should abort, not quit")
	}
	if tui.statusOverride != "正在中止" {
		t.Fatalf("statusOverride after Ctrl+C = %q, want 正在中止", tui.statusOverride)
	}
	// The abort RPC reaches Pi; the fake replies so the goroutine finishes.
	deadline := time.Now().Add(2 * time.Second)
	for {
		sawAbort := false
		for _, cmd := range readFakeCommands(t, logPath) {
			if cmd["type"] == "abort" {
				sawAbort = true
			}
		}
		if sawAbort {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Ctrl+C during compaction did not send abort RPC")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCompactionEndDuringActiveTurnWaitsForSettle(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.busy = true
	tui.onEvent(compactionStartRecord())
	submitPromptForTest(tui, "after turn")
	if len(tui.queued) != 1 {
		t.Fatalf("queued during auto compaction = %d, want 1", len(tui.queued))
	}
	tui.onEvent(compactionSuccessRecord())
	if len(tui.queued) != 1 || !tui.busy {
		t.Fatalf("after compaction success during active turn queued=%d busy=%v, want wait", len(tui.queued), tui.busy)
	}
	if cmds := promptCommands(t, logPath); len(cmds) != 0 {
		t.Fatalf("prompt sent into active turn: %+v", cmds)
	}
	tui.onEvent(sweet.Record{Type: "agent_settled", Raw: json.RawMessage(`{"type":"agent_settled","aborted":false}`)})
	waitPromptResponse(t, tui, "prompt")
	if len(tui.queued) != 0 {
		t.Fatalf("queued after settle = %+v, want drained", tui.queued)
	}
	cmds := promptCommands(t, logPath)
	if len(cmds) != 1 || cmds[0]["message"] != "after turn" || cmds[0]["type"] != "prompt" {
		t.Fatalf("commands after settle = %+v, want prompt after turn", cmds)
	}
}

func TestQueuedComposerFitsWidths(t *testing.T) {
	tui := &tui{
		width: 100, height: 20, model: "deepseek v4.1 flash",
		compacting: true, compactionStarted: time.Unix(1000, 0),
		now: func() time.Time { return time.Unix(1005, 0) },
		queued: []queuedPrompt{
			{text: "first long queued prompt with many words", shown: "first long queued prompt with many words"},
			{text: "第二条待发送的中文消息内容也很长很长很长", shown: "第二条待发送的中文消息内容也很长很长很长"},
			{text: "third queued", shown: "third queued"},
		},
	}
	for _, w := range []int{24, 32, 40, 60, 100} {
		tui.width = w
		rows := frameSegments(tui.frame())
		for row, segs := range rows {
			if row < 1 || row > tui.height {
				t.Fatalf("width %d: out-of-range row %d", w, row)
			}
			used := 0
			for _, seg := range segs {
				used += sweet.DisplayWidth(seg)
			}
			if used > w {
				t.Fatalf("width %d row %d is %d cells: %q", w, row, used, strings.Join(segs, ""))
			}
		}
		if bottom := boxRows(tui.frame())[tui.height]; !strings.Contains(bottom, "✻ 正在压缩") {
			t.Fatalf("width %d bottom = %q, want compacting label even on narrow screens", w, bottom)
		}
	}
}

func waitForCommandType(t *testing.T, logPath, kind string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		for _, cmd := range readFakeCommands(t, logPath) {
			if cmd["type"] == kind {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s command in %s", kind, logPath)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAutoCompactTriggersBeforeSendingWhenOverThreshold(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.autoCompactPercent = 70
	tui.contextWindow = 128000
	tui.contextTokens = 90880 // 71%
	tui.contextKnown = true

	submitPromptForTest(tui, "hello auto")
	if !tui.compacting {
		t.Fatal("context above threshold should start compacting immediately")
	}
	if len(tui.queued) != 1 || tui.queued[0].text != "hello auto" {
		t.Fatalf("queued = %+v, want submitted prompt queued behind compaction", tui.queued)
	}
	if tui.busy || len(tui.history) != 0 {
		t.Fatalf("auto-compacted prompt sent early: busy=%v history=%+v", tui.busy, tui.history)
	}
	bottom := boxRows(tui.frame())[tui.height]
	if !strings.Contains(bottom, "✻ 正在压缩") {
		t.Fatalf("auto-compaction bottom = %q, want loading", bottom)
	}
	all := allRows(boxRows(tui.frame()), tui.height)
	if !strings.Contains(all, "待发 1 条 · 压缩完成后发送") || !strings.Contains(all, "自动压缩：上下文 71%，阈值 70%") {
		t.Fatalf("auto-compaction frame missing pending/reason state:\n%s", all)
	}
	waitForCommandType(t, logPath, "compact")
	if cmds := promptCommands(t, logPath); len(cmds) != 0 {
		t.Fatalf("prompt sent before compaction finished: %+v", cmds)
	}

	tui.onEvent(compactionSuccessRecord())
	if len(tui.queued) != 0 || !tui.busy {
		t.Fatalf("after compaction success queued=%d busy=%v, want drained and sending", len(tui.queued), tui.busy)
	}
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
			t.Fatal("timed out waiting for auto-compacted prompt response")
		}
	}
	cmds := promptCommands(t, logPath)
	if len(cmds) != 1 || cmds[0]["message"] != "hello auto" || cmds[0]["type"] != "prompt" {
		t.Fatalf("prompt after auto-compaction = %+v, want hello auto", cmds)
	}
	if users := userItemTexts(tui.items); len(users) != 1 || users[0] != "hello auto" {
		t.Fatalf("user transcript items = %+v, want original prompt once", users)
	}
}

func TestAutoCompactSkipsBelowThresholdDisabledOrUnknown(t *testing.T) {
	cases := []struct {
		name      string
		threshold int
		tokens    int
		known     bool
		text      string
	}{
		{"below-threshold", 70, 88320, true, "below sends"},
		{"disabled", 0, 122880, true, "disabled sends"},
		{"unknown-context", 70, 122880, false, "unknown sends"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, logPath := newCompactionFakePi(t)
			tui := newCompactionTUI(client)
			tui.autoCompactPercent = tc.threshold
			tui.contextWindow = 128000
			tui.contextTokens = tc.tokens
			tui.contextKnown = tc.known
			submitPromptForTest(tui, tc.text)
			if tui.compacting || len(tui.queued) != 0 || !tui.busy {
				t.Fatalf("compacting=%v queued=%d busy=%v, want direct send", tui.compacting, len(tui.queued), tui.busy)
			}
			waitPromptResponse(t, tui, "prompt")
			cmds := promptCommands(t, logPath)
			if len(cmds) != 1 || cmds[0]["message"] != tc.text || cmds[0]["type"] != "prompt" {
				t.Fatalf("prompt commands = %+v, want direct prompt %q", cmds, tc.text)
			}
			for _, cmd := range readFakeCommands(t, logPath) {
				if cmd["type"] == "compact" {
					t.Fatalf("unexpected compact command: %+v", cmd)
				}
			}
		})
	}
}

func TestAutoCompactRPCErrorClearsLoadingAndPausesPrompt(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.autoCompactPercent = 70
	tui.contextWindow = 128000
	tui.contextTokens = 90880 // 71%
	tui.contextKnown = true
	submitPromptForTest(tui, "wait after error")
	waitForCommandType(t, logPath, "compact")

	tui.onResponse(cmdResult{kind: "slash:compact", err: errors.New("boom")})
	if tui.compacting {
		t.Fatal("RPC failure without events should clear compacting loading")
	}
	if !strings.Contains(tui.compactionErr, "压缩请求失败：boom") {
		t.Fatalf("compactionErr = %q, want request failure", tui.compactionErr)
	}
	if len(tui.queued) != 1 || tui.queued[0].text != "wait after error" || tui.busy {
		t.Fatalf("after request failure queued=%+v busy=%v, want paused prompt", tui.queued, tui.busy)
	}
	if bottom := boxRows(tui.frame())[tui.height]; !strings.Contains(bottom, "压缩失败") {
		t.Fatalf("bottom after RPC failure = %q, want 压缩失败", bottom)
	}
	if cmds := promptCommands(t, logPath); len(cmds) != 0 {
		t.Fatalf("prompt sent after RPC failure: %+v", cmds)
	}
}

func TestAlreadyCompactedIsBenignAndDrainsQueue(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.onEvent(compactionStartRecord())
	submitPromptForTest(tui, "after already compacted")
	if len(tui.queued) != 1 {
		t.Fatalf("queued before already-compacted = %+v, want one", tui.queued)
	}

	tui.onEvent(compactionAlreadyCompactedRecord())
	if tui.compacting || tui.compactionErr != "" || tui.compactionAborted {
		t.Fatalf("already compacted state compacting=%v err=%q aborted=%v, want clean", tui.compacting, tui.compactionErr, tui.compactionAborted)
	}
	waitPromptResponse(t, tui, "prompt")
	if len(tui.queued) != 0 {
		t.Fatalf("queued after already compacted = %+v, want drained", tui.queued)
	}
	cmds := promptCommands(t, logPath)
	if len(cmds) != 1 || cmds[0]["message"] != "after already compacted" {
		t.Fatalf("prompts after already compacted = %+v, want queued prompt sent", cmds)
	}
	if rows := boxRows(tui.frame()); strings.Contains(rows[tui.height], "压缩失败") {
		t.Fatalf("already compacted footer = %q, must not stay in failure", rows[tui.height])
	}

	tui.onResponse(cmdResult{kind: "slash:compact", resp: sweet.Record{Success: false, Error: "Already compacted"}})
	foundBenign := false
	for _, it := range tui.items {
		if it.kind != itemNote {
			continue
		}
		if strings.Contains(it.text, "压缩失败") || strings.Contains(it.text, "错误：Already compacted") {
			t.Fatalf("already compacted left a failure note: %+v", tui.items)
		}
		if strings.Contains(it.text, "上下文已是压缩状态") {
			foundBenign = true
		}
	}
	if !foundBenign {
		t.Fatalf("already compacted benign note missing: %+v", tui.items)
	}
	if tui.compactionErr != "" {
		t.Fatalf("already compacted response set error %q", tui.compactionErr)
	}
}

func TestNothingToCompactIsBenignAndDrainsQueue(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	tui.onEvent(compactionStartRecord())
	submitPromptForTest(tui, "继续")
	if len(tui.queued) != 1 {
		t.Fatalf("queued before nothing-to-compact = %+v, want one", tui.queued)
	}

	tui.onEvent(compactionNothingToCompactRecord())
	if tui.compacting || tui.compactionErr != "" || tui.compactionAborted {
		t.Fatalf("nothing-to-compact state compacting=%v err=%q aborted=%v, want clean", tui.compacting, tui.compactionErr, tui.compactionAborted)
	}
	waitPromptResponse(t, tui, "prompt")
	if len(tui.queued) != 0 {
		t.Fatalf("queued after nothing-to-compact = %+v, want drained", tui.queued)
	}
	cmds := promptCommands(t, logPath)
	if len(cmds) != 1 || cmds[0]["message"] != "继续" {
		t.Fatalf("prompts after nothing-to-compact = %+v, want queued prompt sent", cmds)
	}
	if rows := boxRows(tui.frame()); strings.Contains(rows[tui.height], "压缩失败") {
		t.Fatalf("nothing-to-compact footer = %q, must not stay in failure", rows[tui.height])
	}
	for _, it := range tui.items {
		if it.kind == itemNote && strings.Contains(it.text, "压缩失败") {
			t.Fatalf("nothing-to-compact left a failure note: %+v", tui.items)
		}
	}
	if !alreadyCompactedReason("Compaction failed: Nothing to compact (session too small)") || !alreadyCompactedReason("Nothing to compact") || !alreadyCompactedReason("Already compacted") {
		t.Fatalf("alreadyCompactedReason missed a nothing-to-compact message")
	}
	if alreadyCompactedReason("Compaction failed: summarizer unavailable") {
		t.Fatalf("alreadyCompactedReason matched a real failure")
	}
}

func TestAlreadyCompactedResponseBeforeEventsDrainsQueue(t *testing.T) {
	client, logPath := newCompactionFakePi(t)
	tui := newCompactionTUI(client)
	// Same in-flight state requestAutoCompaction establishes, without the
	// fake Pi's own compact response racing the prompt response we assert on.
	tui.compacting = true
	tui.contextKnown = true
	tui.contextTokens = 90880
	tui.queued = []queuedPrompt{{text: "queued behind auto compaction", shown: "queued behind auto compaction"}}
	if !tui.compacting || len(tui.queued) != 1 {
		t.Fatalf("auto compaction state compacting=%v queued=%d, want active with one queued", tui.compacting, len(tui.queued))
	}

	// Pi may reject the RPC before Sweet drains the matching compaction events.
	tui.onResponse(cmdResult{kind: "slash:compact", resp: sweet.Record{Success: false, Error: "Already compacted"}})
	if tui.compacting || tui.compactionErr != "" {
		t.Fatalf("response-first state compacting=%v err=%q, want clean", tui.compacting, tui.compactionErr)
	}
	waitPromptResponse(t, tui, "prompt")
	if cmds := promptCommands(t, logPath); len(cmds) != 1 || cmds[0]["message"] != "queued behind auto compaction" {
		t.Fatalf("prompts after response-first already compacted = %+v", cmds)
	}

	// The trailing events for the same request must not reopen it as a failure.
	tui.onEvent(compactionStartRecord())
	tui.onEvent(compactionAlreadyCompactedRecord())
	if tui.compacting || tui.compactionErr != "" || len(tui.queued) != 0 {
		t.Fatalf("after trailing events compacting=%v err=%q queued=%d", tui.compacting, tui.compactionErr, len(tui.queued))
	}
}
