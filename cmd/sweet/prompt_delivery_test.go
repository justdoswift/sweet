package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

func newPromptDeliveryFakePi(t *testing.T, disposition string, reject bool) (*sweet.Client, string) {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "commands.jsonl")
	rejectFlag := "0"
	if reject {
		rejectFlag = "1"
	}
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
		"    if kind in ('prompt', 'steer'):\n" +
		"        if os.environ.get('FAKE_REJECT') == '1':\n" +
		"            print(json.dumps({'type': 'response', 'id': cmd.get('id'), 'command': kind, 'success': False, 'error': 'Agent is already processing'}), flush=True)\n" +
		"        else:\n" +
		"            print(json.dumps({'type': 'response', 'id': cmd.get('id'), 'command': kind, 'success': True, 'data': {'disposition': os.environ.get('FAKE_DISPOSITION', 'started')}}), flush=True)\n"
	if err := os.WriteFile(script, []byte(src), 0o755); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(),
		"FAKE_PI_LOG="+logPath,
		"FAKE_DISPOSITION="+disposition,
		"FAKE_REJECT="+rejectFlag,
	)
	client, err := sweet.Start(sweet.Config{Pi: script, Dir: dir, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, logPath
}

func waitPromptResult(t *testing.T, tui *tui) cmdResult {
	t.Helper()
	select {
	case r := <-tui.responses:
		return r
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for prompt response")
		return cmdResult{}
	}
}

func TestBusySubmitUsesPromptSteeringBehaviorAndStartsIdleRun(t *testing.T) {
	client, logPath := newPromptDeliveryFakePi(t, "started", false)
	tui := &tui{
		client: client, responses: make(chan cmdResult, 4),
		width: 100, height: 24, model: "m", busy: true,
		checklist: []checklistItem{{Text: "old task", Status: "pending"}}, checklistOpen: true,
	}
	submitPromptForTest(tui, "late instruction")
	r := waitPromptResult(t, tui)
	if r.kind != "steer" || r.err != nil || !r.resp.Success {
		t.Fatalf("result = %+v, want accepted local steer", r)
	}
	cmds := readFakeCommands(t, logPath)
	if len(cmds) != 1 || cmds[0]["type"] != "prompt" || cmds[0]["streamingBehavior"] != "steer" {
		t.Fatalf("commands = %+v, want prompt with streamingBehavior steer (never raw idle steer)", cmds)
	}
	tui.onResponse(r)
	if !tui.busy {
		t.Fatal("started run should leave TUI busy")
	}
	if len(tui.checklist) != 0 || tui.checklistOpen {
		t.Fatalf("idle-started run kept old task checklist: %+v open=%v", tui.checklist, tui.checklistOpen)
	}
}

func TestRejectedPromptRestoresInputAndRemovesOptimisticTranscript(t *testing.T) {
	client, logPath := newPromptDeliveryFakePi(t, "started", true)
	tui := &tui{
		client: client, responses: make(chan cmdResult, 4),
		width: 100, height: 24, model: "m",
	}
	img := sweet.Image{Type: "image", Data: "abc", MimeType: "image/png"}
	tui.input = []rune("do not lose me")
	tui.cursor = len(tui.input)
	tui.images = []sweet.Image{img}
	tui.submit()
	r := waitPromptResult(t, tui)
	tui.onResponse(r)
	if tui.busy {
		t.Fatal("rejected prompt left TUI busy")
	}
	if got := string(tui.input); got != "do not lose me" {
		t.Fatalf("restored input = %q, want original prompt", got)
	}
	if tui.cursor != len(tui.input) {
		t.Fatalf("cursor = %d, want %d", tui.cursor, len(tui.input))
	}
	if len(tui.images) != 1 || tui.images[0].Data != "abc" {
		t.Fatalf("restored images = %+v, want original attachment", tui.images)
	}
	if users := userItemTexts(tui.items); len(users) != 0 {
		t.Fatalf("optimistic user transcript survived rejection: %+v", users)
	}
	if len(tui.history) != 0 {
		t.Fatalf("history = %+v, want rejected prompt removed", tui.history)
	}
	if len(tui.items) == 0 {
		t.Fatal("missing rejection note")
	}
	note := tui.items[len(tui.items)-1].text
	if !strings.Contains(note, "错误：Agent is already processing") || !strings.Contains(note, "已恢复输入") {
		t.Fatalf("rejection note = %q", note)
	}
	cmds := readFakeCommands(t, logPath)
	if len(cmds) != 1 || cmds[0]["type"] != "prompt" || cmds[0]["streamingBehavior"] != "steer" {
		t.Fatalf("commands = %+v, want failed prompt with steering behavior", cmds)
	}
}

func TestFailedSteerRestoresAfterExistingDraft(t *testing.T) {
	tui := &tui{
		width: 100, height: 24, model: "m", busy: true,
		input: []rune("draft"), cursor: 5,
	}
	img := sweet.Image{Type: "image", Data: "abc", MimeType: "image/png"}
	tui.onResponse(cmdResult{
		kind: "steer", err: errors.New("pi exited"),
		text: "lost steer", shown: "lost steer", images: []sweet.Image{img},
	})
	if got := string(tui.input); got != "draft\nlost steer" {
		t.Fatalf("input = %q, want existing draft plus failed steer", got)
	}
	if tui.cursor != len(tui.input) {
		t.Fatalf("cursor = %d, want %d", tui.cursor, len(tui.input))
	}
	if len(tui.images) != 1 || tui.images[0].Data != "abc" {
		t.Fatalf("images = %+v, want restored attachment", tui.images)
	}
	if !tui.busy {
		t.Fatal("failed steer on an active turn must not clear busy")
	}
	note := tui.items[len(tui.items)-1].text
	if !strings.Contains(note, "错误：pi exited") || !strings.Contains(note, "已恢复输入") {
		t.Fatalf("failure note = %q", note)
	}
}

func TestImageOnlySubmitDoesNotInjectPlaceholderText(t *testing.T) {
	client, logPath := newPromptDeliveryFakePi(t, "started", false)
	tui := &tui{
		client: client, responses: make(chan cmdResult, 4),
		width: 100, height: 24, model: "m",
	}
	img := sweet.Image{Type: "image", Data: "abc", MimeType: "image/png"}
	tui.images = []sweet.Image{img}
	tui.submit()
	r := waitPromptResult(t, tui)
	if r.text != "" {
		t.Fatalf("submitted text = %q, want empty when only images were attached", r.text)
	}
	cmds := readFakeCommands(t, logPath)
	if len(cmds) != 1 || cmds[0]["type"] != "prompt" {
		t.Fatalf("commands = %+v, want one prompt", cmds)
	}
	if msg, _ := cmds[0]["message"].(string); msg != "" {
		t.Fatalf("prompt message = %q, want empty", msg)
	}
	images, _ := cmds[0]["images"].([]any)
	if len(images) != 1 {
		t.Fatalf("prompt images = %+v, want the attached image", cmds[0]["images"])
	}
	if users := userItemTexts(tui.items); len(users) != 1 || users[0] != "[图片 1]" {
		t.Fatalf("user transcript = %+v, want only the image label", users)
	}
}
