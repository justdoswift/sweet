package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

func newChecklistTaskClient(t *testing.T) *sweet.Client {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-pi")
	src := "#!/usr/bin/env python3\n" +
		"import sys, json\n" +
		"for line in sys.stdin:\n" +
		"    try:\n" +
		"        cmd = json.loads(line)\n" +
		"    except Exception:\n" +
		"        continue\n" +
		"    if cmd.get(\"type\") in (\"prompt\", \"steer\"):\n" +
		"        print(json.dumps({\"type\": \"response\", \"id\": cmd.get(\"id\"), \"command\": cmd[\"type\"], \"success\": True, \"data\": {\"disposition\": \"started\"}}), flush=True)\n"
	if err := os.WriteFile(script, []byte(src), 0o755); err != nil {
		t.Fatal(err)
	}
	client, err := sweet.Start(sweet.Config{Pi: script, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func checklistTaskTUI(t *testing.T) *tui {
	t.Helper()
	client := newChecklistTaskClient(t)
	todos := make([]checklistItem, 7)
	for i := range todos {
		todos[i] = checklistItem{Text: "Step", Status: "completed"}
	}
	return &tui{
		client: client, responses: make(chan cmdResult, 4),
		width: 100, height: 24, model: "m",
		checklist: todos, checklistOpen: true, checklistScroll: 2, checklistVisible: 3,
	}
}

func waitPromptResponse(t *testing.T, tui *tui, kind string) {
	t.Helper()
	select {
	case r := <-tui.responses:
		if r.kind != kind || r.err != nil || !r.resp.Success {
			t.Fatalf("response = %+v, want successful %s", r, kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s response", kind)
	}
}

func TestNewTaskClearsPreviousChecklist(t *testing.T) {
	tui := checklistTaskTUI(t)
	if rows := boxRows(tui.frame()); !strings.Contains(allRows(rows, tui.height), "7/7") {
		t.Fatalf("precondition: previous checklist badge missing:\n%s", allRows(rows, tui.height))
	}

	tui.input = []rune("start a new task")
	tui.cursor = len(tui.input)
	tui.submit()
	waitPromptResponse(t, tui, "prompt")

	if len(tui.checklist) != 0 || tui.checklistOpen || tui.checklistScroll != 0 || tui.checklistVisible != 0 {
		t.Fatalf("new task kept previous checklist state: %+v open=%v scroll=%d visible=%d", tui.checklist, tui.checklistOpen, tui.checklistScroll, tui.checklistVisible)
	}
	rows := boxRows(tui.frame())
	if strings.Contains(allRows(rows, tui.height), "7/7") || tui.checklistHit.row != 0 {
		t.Fatalf("previous checklist badge survived the new task: hit=%+v\n%s", tui.checklistHit, allRows(rows, tui.height))
	}
}

func TestSteerKeepsCurrentChecklist(t *testing.T) {
	tui := checklistTaskTUI(t)
	tui.busy = true
	tui.input = []rune("keep going")
	tui.cursor = len(tui.input)
	tui.submit()
	waitPromptResponse(t, tui, "steer")

	if len(tui.checklist) != 7 || !tui.checklistOpen || tui.checklistScroll != 2 || tui.checklistVisible != 3 {
		t.Fatalf("steer changed checklist state: %+v open=%v scroll=%d visible=%d", tui.checklist, tui.checklistOpen, tui.checklistScroll, tui.checklistVisible)
	}
}
