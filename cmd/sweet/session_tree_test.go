package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestParseSessionTreeChoicesFollowsBranchesAndSkipsMetadata(t *testing.T) {
	raw := json.RawMessage(`{
  "leafId": "a2",
  "tree": [
    {"entry":{"type":"message","id":"u1","parentId":null,"message":{"role":"user","content":"检查红绿灯位置"}},"children":[
      {"entry":{"type":"model_change","id":"mc","parentId":"u1","provider":"p","modelId":"m"},"children":[
        {"entry":{"type":"message","id":"a1","parentId":"mc","message":{"role":"assistant","content":[{"type":"text","text":"先看代码"}]}},"children":[
          {"entry":{"type":"message","id":"t1","parentId":"a1","message":{"role":"toolResult","toolName":"read","content":[{"type":"text","text":"package main"}]}},"children":[]},
          {"entry":{"type":"message","id":"u2","parentId":"a1","message":{"role":"user","content":[{"type":"text","text":"把标题改一下"},{"type":"image"}]}},"children":[
            {"entry":{"type":"message","id":"a2","parentId":"u2","message":{"role":"assistant","content":[{"type":"text","text":"好的，已修改"}]}},"children":[]}
          ]},
          {"entry":{"type":"message","id":"a3","parentId":"a1","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"bash","arguments":{}}]}},"children":[]}
        ]}
      ]},
      {"entry":{"type":"branch_summary","id":"b1","parentId":"u1","summary":"另一条分支的摘要"},"children":[]}
    ]}
  ]
}`)
	choices := parseSessionTreeChoices(raw)
	ids := make([]string, len(choices))
	for i, c := range choices {
		ids[i] = c.id
	}
	// model_change is metadata: hidden, its child assistant is promoted.
	for _, want := range []string{"u1", "a1", "t1", "u2", "a2", "a3", "b1"} {
		found := false
		for _, id := range ids {
			found = found || id == want
		}
		if !found {
			t.Errorf("choices %v missing %s", ids, want)
		}
	}
	for _, id := range ids {
		if id == "mc" {
			t.Errorf("metadata entry leaked into tree picker: %v", ids)
		}
	}
	byID := map[string]sessionChoice{}
	for _, c := range choices {
		byID[c.id] = c
	}
	if got := byID["u1"]; got.text != "检查红绿灯位置" || !strings.Contains(got.label, "你 · 检查红绿灯位置") || !got.active || got.current {
		t.Errorf("user root = %+v", got)
	}
	if got := byID["u2"]; got.text != "把标题改一下" || !strings.Contains(got.label, "你 · 把标题改一下") || !got.active || got.current {
		t.Errorf("user branch = %+v", got)
	}
	if got := byID["a2"]; !got.current || !got.active || got.text != "" || !strings.Contains(got.label, "助手 · 好的，已修改") {
		t.Errorf("current leaf = %+v", got)
	}
	if got := byID["a3"]; got.active || got.current || !strings.Contains(got.label, "调用 bash") {
		t.Errorf("assistant tool-only entry = %+v", got)
	}
	if got := byID["b1"]; got.active || !strings.Contains(got.label, "分支摘要 · 另一条分支的摘要") {
		t.Errorf("other branch summary = %+v", got)
	}
	// u2 is deeper than u1, and u2's assistant sits inside its subtree.
	if len(byID["u2"].prefix) <= len(byID["u1"].prefix) {
		t.Errorf("tree indentation collapsed: u1=%q u2=%q", byID["u1"].prefix, byID["u2"].prefix)
	}
}

func TestParseSessionTreeLinearChainStaysReadable(t *testing.T) {
	const depth = 80
	node := fmt.Sprintf(`{"entry":{"type":"message","id":"n%d","parentId":"n%d","message":{"role":"user","content":"消息 %d"}},"children":[]}`, depth-1, depth-2, depth-1)
	for i := depth - 2; i >= 0; i-- {
		parent := fmt.Sprintf(`"n%d"`, i-1)
		if i == 0 {
			parent = "null"
		}
		node = fmt.Sprintf(`{"entry":{"type":"message","id":"n%d","parentId":%s,"message":{"role":"user","content":"消息 %d"}},"children":[%s]}`, i, parent, i, node)
	}
	raw := []byte(fmt.Sprintf(`{"leafId":"n%d","tree":[%s]}`, depth-1, node))
	choices := parseSessionTreeChoices(raw)
	if len(choices) != depth {
		t.Fatalf("choices = %d, want %d", len(choices), depth)
	}
	for _, c := range choices {
		if c.prefix != "" {
			t.Fatalf("linear chain row %q got %q indent, want no indent", c.label, c.prefix)
		}
	}
	tui := &tui{width: 80, height: 28, model: "pi"}
	tui.openSessionPicker(sessionPickerTree, choices)
	frame := stripANSI(tui.frame())
	if !strings.Contains(frame, "消息 79") {
		t.Fatalf("deepest row label is not visible:\n%s", frame)
	}
}

func TestParseForkChoicesNewestFirstAndKeepsFullText(t *testing.T) {
	raw := json.RawMessage(`{"messages":[{"entryId":"u1","text":"第一条"},{"entryId":"u2","text":"第二条完整内容"},{"entryId":"","text":"skip"}]}`)
	choices := parseForkChoices(raw)
	if len(choices) != 2 {
		t.Fatalf("choices = %+v, want 2", choices)
	}
	if choices[0].id != "u2" || choices[0].text != "第二条完整内容" || choices[0].label != "第二条完整内容" {
		t.Errorf("newest fork choice = %+v", choices[0])
	}
	if choices[1].id != "u1" {
		t.Errorf("older fork choice = %+v", choices[1])
	}
}

func TestSessionTreePickerNavigationAndMouseSelection(t *testing.T) {
	tui := &tui{width: 80, height: 28, model: "pi", responses: make(chan cmdResult, 2)}
	choices := []sessionChoice{
		{id: "u1", text: "first", label: "你 · first", prefix: "├─ "},
		{id: "a1", label: "助手 · second", prefix: "└─ ", active: true, current: true},
	}
	tui.openSessionPicker(sessionPickerTree, choices)
	if !tui.sessionPicker.open || tui.sessionPicker.cursor != 1 {
		t.Fatalf("opened picker cursor = %d, want current leaf at 1", tui.sessionPicker.cursor)
	}
	frame := tui.frame()
	plain := stripANSI(frame)
	for _, want := range []string{"会话树", "2/2", "● ", "你 · first", "助手 · second", "Enter 切换分支"} {
		if !strings.Contains(plain, want) {
			t.Errorf("tree panel missing %q:\n%s", want, plain)
		}
	}
	if tui.sessionPicker.top == 0 || len(tui.sessionPicker.hits) == 0 {
		t.Fatalf("tree panel bounds/hits missing: top=%d hits=%v", tui.sessionPicker.top, tui.sessionPicker.hits)
	}
	// Selecting by clicking the first row moves the cursor there, then Enter
	// reduces to a no-client callSlash note; the panel closes first.
	for row, idx := range tui.sessionPicker.hits {
		if idx == 0 {
			tui.onMouse(keyEvent{kind: keyMouse, button: 0, x: 10, y: row})
			if tui.sessionPicker.cursor != 0 || tui.sessionPicker.open {
				t.Fatalf("mouse select: cursor=%d open=%v", tui.sessionPicker.cursor, tui.sessionPicker.open)
			}
			break
		}
	}
	tui.openSessionPicker(sessionPickerFork, []sessionChoice{{id: "u1", text: "first", label: "first"}, {id: "u2", label: "second"}})
	tui.onKey(keyEvent{kind: keyDown})
	if tui.sessionPicker.cursor != 1 {
		t.Fatalf("down cursor = %d, want 1", tui.sessionPicker.cursor)
	}
	tui.onKey(keyEvent{kind: keyUp})
	tui.onKey(keyEvent{kind: keyEsc})
	if tui.sessionPicker.open {
		t.Fatal("Esc should close the fork picker")
	}
}
