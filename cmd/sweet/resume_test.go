package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

func writeResumeSessionFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestResumeIsInThePalette(t *testing.T) {
	u := newSwitchTui(t)
	found := false
	for _, c := range u.slashCommandList() {
		if c.Name == "resume" {
			found = true
			if !c.Builtin || c.Description == "" {
				t.Fatalf("resume command = %+v", c)
			}
		}
	}
	if !found {
		t.Fatal("resume missing from the palette")
	}
}

func TestReadResumeSessionMetadata(t *testing.T) {
	dir := t.TempDir()
	p := writeResumeSessionFile(t, dir, "a.jsonl", strings.Join([]string{
		`{"type":"session","id":"sess-a","timestamp":"2026-12-25T10:00:00.000Z","cwd":"/tmp/proj"}`,
		`{"type":"message","id":"u1","timestamp":"2026-12-25T10:01:00.000Z","message":{"role":"user","content":"修复登录崩溃"}}`,
		`{"type":"message","id":"a1","timestamp":"2026-12-25T10:02:00.000Z","message":{"role":"assistant","content":[{"type":"text","text":"好的"}]}}`,
		`{"type":"session_info","id":"n1","name":"登录问题排查"}`,
	}, "\n"))
	s, ok := readResumeSession(p)
	if !ok {
		t.Fatal("session not parsed")
	}
	if s.ID != "sess-a" || s.Cwd != "/tmp/proj" || s.Name != "登录问题排查" || s.FirstMessage != "修复登录崩溃" || s.Messages != 2 {
		t.Fatalf("session = %+v", s)
	}
	if got := s.Modified.UTC().Format(time.RFC3339); got != "2026-12-25T10:02:00Z" {
		t.Fatalf("modified = %s", got)
	}
}

func TestListResumeChoicesSortsAndMarksCurrent(t *testing.T) {
	dir := t.TempDir()
	older := writeResumeSessionFile(t, dir, "old.jsonl", strings.Join([]string{
		`{"type":"session","id":"old","timestamp":"2026-12-24T08:00:00Z","cwd":"/tmp/proj"}`,
		`{"type":"message","id":"u1","timestamp":"2026-12-24T08:01:00Z","message":{"role":"user","content":"旧会话的问题"}}`,
	}, "\n"))
	newer := writeResumeSessionFile(t, dir, "new.jsonl", strings.Join([]string{
		`{"type":"session","id":"new","timestamp":"2026-12-25T08:00:00Z","cwd":"/tmp/proj"}`,
		`{"type":"session_info","id":"n1","name":"新会话"}`,
		`{"type":"message","id":"u1","timestamp":"2026-12-25T08:01:00Z","message":{"role":"user","content":"继续这个"}}`,
	}, "\n"))
	writeResumeSessionFile(t, dir, "broken.jsonl", "not json\n")
	choices := listResumeChoices(dir, older, "old")
	if len(choices) != 2 {
		t.Fatalf("choices = %+v", choices)
	}
	if choices[0].id != newer || !strings.Contains(choices[0].label, "新会话") || !strings.Contains(choices[0].label, "1 条") || choices[0].current {
		t.Fatalf("newest choice = %+v", choices[0])
	}
	if choices[1].id != older || !choices[1].current || !strings.Contains(choices[1].label, "旧会话的问题") {
		t.Fatalf("older choice = %+v", choices[1])
	}
}

func TestResumeSlashOpensPickerAndFilters(t *testing.T) {
	dir := t.TempDir()
	cur := writeResumeSessionFile(t, dir, "cur.jsonl", strings.Join([]string{
		`{"type":"session","id":"cur","timestamp":"2026-12-25T08:00:00Z","cwd":"/tmp/proj"}`,
		`{"type":"message","id":"u1","timestamp":"2026-12-25T08:01:00Z","message":{"role":"user","content":"当前会话的内容"}}`,
	}, "\n"))
	other := writeResumeSessionFile(t, dir, "other.jsonl", strings.Join([]string{
		`{"type":"session","id":"other","timestamp":"2026-12-24T08:00:00Z","cwd":"/tmp/proj"}`,
		`{"type":"message","id":"u1","timestamp":"2026-12-24T08:01:00Z","message":{"role":"user","content":"修复支付回调"}}`,
	}, "\n"))
	u := &tui{sessionFile: cur, sessionID: "cur", items: nil, responses: make(chan cmdResult, 4)}
	u.runResumeSlash("")
	if !u.sessionPicker.open || u.sessionPicker.mode != sessionPickerResume || len(u.sessionPicker.items) != 2 {
		t.Fatalf("picker = open:%v mode:%v items:%+v", u.sessionPicker.open, u.sessionPicker.mode, u.sessionPicker.items)
	}
	for i, c := range u.sessionPicker.items {
		if c.id == cur {
			u.sessionPicker.cursor = i
		}
	}
	u.chooseSessionPicker()
	if got := lastNote(u); !strings.Contains(got, "已经是当前会话") {
		t.Fatalf("current note = %q", got)
	}
	u.runResumeSlash("支付")
	if u.sessionPicker.open {
		t.Fatal("unique match should switch without opening the picker")
	}
	if got := lastNote(u); !strings.Contains(got, "未连接到 Pi") {
		t.Fatalf("note = %q", got)
	}
	u2 := &tui{sessionFile: cur, sessionID: "cur", responses: make(chan cmdResult, 4)}
	u2.runResumeSlash("jsonl")
	if !u2.sessionPicker.open || len(u2.sessionPicker.items) != 2 {
		t.Fatalf("filtered picker = %+v", u2.sessionPicker)
	}
	u3 := &tui{sessionFile: cur, sessionID: "cur"}
	u3.runResumeSlash("不存在的关键词")
	if got := lastNote(u3); !strings.Contains(got, "没有找到匹配的会话") {
		t.Fatalf("no match note = %q", got)
	}
	_ = other
}

func TestResumeEmptyFolderNote(t *testing.T) {
	dir := t.TempDir()
	cur := writeResumeSessionFile(t, dir, "cur.jsonl", `{"type":"session","id":"cur","timestamp":"2026-12-25T08:00:00Z","cwd":"/tmp/proj"}`)
	u := &tui{sessionFile: cur, sessionID: "cur"}
	u.runResumeSlash("")
	if !u.sessionPicker.open {
		t.Fatal("expected picker with the current session")
	}
	u4 := &tui{sessionFile: filepath.Join(t.TempDir(), "none.jsonl")}
	u4.runResumeSlash("")
	if got := lastNote(u4); !strings.Contains(got, "还没有可恢复的历史会话") {
		t.Fatalf("empty note = %q", got)
	}
}

func TestResumeEmptyFolderWithNoSession(t *testing.T) {
	dir := t.TempDir()
	u := &tui{cwd: dir, sessionID: "none"}
	old, had := os.LookupEnv("PI_CODING_AGENT_DIR")
	t.Cleanup(func() {
		if had {
			os.Setenv("PI_CODING_AGENT_DIR", old)
		} else {
			os.Unsetenv("PI_CODING_AGENT_DIR")
		}
	})
	os.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	u.runResumeSlash("")
	if got := lastNote(u); !strings.Contains(got, "还没有可恢复的历史会话") {
		t.Fatalf("empty dir note = %q", got)
	}
}

func TestResumeResponseSwitchesThroughPi(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "commands.jsonl")
	sessionPath := filepath.Join(dir, "target.jsonl")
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
		"    data = {}\n" +
		"    if kind == 'switch_session':\n" +
		"        data = {'cancelled': False}\n" +
		"    elif kind == 'get_state':\n" +
		"        data = {'model': {'id': 'm', 'name': 'M', 'provider': 'p', 'contextWindow': 128000}, 'thinkingLevel': 'high', 'sessionFile': os.environ.get('FAKE_SESSION_FILE', ''), 'sessionId': 'sess-switched'}\n" +
		"    elif kind == 'get_messages':\n" +
		"        data = {'messages': []}\n" +
		"    elif kind == 'get_commands':\n" +
		"        data = {'commands': []}\n" +
		"    print(json.dumps({'type': 'response', 'id': cmd.get('id'), 'command': kind, 'success': True, 'data': data}), flush=True)\n"
	if err := os.WriteFile(script, []byte(src), 0o755); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "FAKE_PI_LOG="+logPath, "FAKE_SESSION_FILE="+sessionPath)
	client, err := sweet.Start(sweet.Config{Pi: script, Dir: dir, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	u := &tui{client: client, responses: make(chan cmdResult, 4), items: []item{{kind: itemNote, text: "旧内容"}}}
	u.callSlash("resume", map[string]any{"type": "switch_session", "sessionPath": sessionPath}, 5*time.Second, "目标会话")
	select {
	case r := <-u.responses:
		if r.err != nil || !r.resp.Success {
			t.Fatalf("switch result = %+v", r)
		}
		u.onResponse(r)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for switch_session response")
	}
	if u.sessionID != "sess-switched" || u.sessionFile != sessionPath {
		t.Fatalf("session after resume = id:%q file:%q", u.sessionID, u.sessionFile)
	}
	var found bool
	for _, it := range u.items {
		if it.kind == itemNote && strings.Contains(it.text, "已恢复会话：目标会话") {
			found = true
		}
	}
	if !found {
		t.Fatalf("items after resume = %+v", u.items)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var sawSwitch bool
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var cmd map[string]any
		if json.Unmarshal([]byte(line), &cmd) != nil {
			continue
		}
		if cmd["type"] == "switch_session" {
			sawSwitch = true
			if cmd["sessionPath"] != sessionPath {
				t.Fatalf("switch_session path = %v", cmd["sessionPath"])
			}
		}
	}
	if !sawSwitch {
		t.Fatalf("fake pi log missing switch_session: %s", raw)
	}
}
