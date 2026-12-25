package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"strings"

	"github.com/justdoswift/sweet/sweet"
)

// restoreHistory replays a saved Pi conversation into the transcript so
// sweet --continue and sweet --session <id> reopen with the old chat visible.
// Thinking stays hidden, tool calls collapse to the same summary rows as a
// live turn.
func (t *tui) restoreHistory(raw []json.RawMessage) {
	type historyMessage struct {
		Role        string          `json:"role"`
		StopReason  string          `json:"stopReason"`
		Content     json.RawMessage `json:"content"`
		ToolCallID  string          `json:"toolCallId"`
		ToolName    string          `json:"toolName"`
		Details     json.RawMessage `json:"details"`
		NestedCalls json.RawMessage `json:"nestedCalls"`
		IsError     bool            `json:"isError"`
		Usage       *sweet.Usage    `json:"usage"`
	}
	type block struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	parse := func(raw json.RawMessage) (string, int, []toolCall) {
		if len(raw) == 0 {
			return "", 0, nil
		}
		var text string
		if json.Unmarshal(raw, &text) == nil {
			return text, 0, nil
		}
		var blocks []block
		if json.Unmarshal(raw, &blocks) != nil {
			return "", 0, nil
		}
		var sb strings.Builder
		images := 0
		var calls []toolCall
		for _, b := range blocks {
			switch b.Type {
			case "text":
				sb.WriteString(b.Text)
			case "image":
				images++
			case "toolCall":
				if b.Name == "checklist" {
					// The checklist is the composer badge and popup, not a
					// transcript step; its result details rebuild the list.
					continue
				}
				c := toolCall{name: b.Name, args: briefArgs(b.Arguments), toolID: b.ID, ops: opsFromToolArgs(b.Name, b.Arguments)}
				if b.Name == "subagent" {
					startSubagentCall(&c, b.Arguments)
				}
				calls = append(calls, c)
			}
		}
		return sb.String(), images, calls
	}
	type callPos struct{ item, tool int }
	positions := map[string]callPos{}
	for _, rm := range raw {
		var m historyMessage
		if json.Unmarshal(rm, &m) != nil {
			continue
		}
		switch m.Role {
		case "note":
			text, _, _ := parse(m.Content)
			if text = strings.TrimSpace(text); text != "" {
				t.items = append(t.items, item{kind: itemNote, text: text})
			}
		case "user":
			text, images, _ := parse(m.Content)
			label := strings.TrimSpace(text)
			if images > 0 {
				chips := strings.TrimSpace(strings.Repeat("[image] ", images))
				if label == "" {
					label = chips
				} else {
					label = chips + " " + label
				}
			}
			if label != "" {
				t.items = append(t.items, item{kind: itemUser, text: label})
			}
		case "assistant":
			text, _, calls := parse(m.Content)
			if strings.TrimSpace(text) != "" {
				conclusion := len(calls) == 0 && m.StopReason == "stop"
				t.items = append(t.items, item{kind: itemAssistant, text: text, conclusion: conclusion})
			}
			if len(calls) > 0 {
				idx := len(t.items)
				baseTool := 0
				if idx > 0 && t.items[idx-1].kind == itemToolGroup {
					idx--
					baseTool = len(t.items[idx].tools)
					t.items[idx].tools = append(t.items[idx].tools, calls...)
				} else {
					t.items = append(t.items, item{kind: itemToolGroup, tools: calls})
				}
				for j, c := range calls {
					if c.toolID != "" {
						positions[c.toolID] = callPos{idx, baseTool + j}
					}
				}
			}
			if m.StopReason == "stop" && len(calls) == 0 {
				// Mirror a live normal finish: an omitted final checklist write
				// must not come back as unfinished work after reopening.
				t.completeChecklist()
			}
			if m.Usage != nil && m.Usage.TotalTokens > 0 {
				t.tokens = m.Usage.TotalTokens
			}
			if m.StopReason != "aborted" && m.StopReason != "error" {
				if n := contextTokenCount(m.Usage); n > 0 {
					t.contextTokens = n
					t.contextKnown = true
				}
			}
		case "toolResult":
			if m.ToolName == "checklist" && !m.IsError {
				if items, ok := parseChecklistPayload(m.Details); ok {
					t.applyChecklist(items)
				}
			}
			// In Sweet's default codemode environment the checklist is a nested
			// call recorded on the parent tool result's nestedCalls list.
			if len(m.NestedCalls) > 0 && !m.IsError {
				var nested struct {
					Calls []struct {
						Name      string          `json:"name"`
						Status    string          `json:"status"`
						Arguments json.RawMessage `json:"arguments"`
					} `json:"calls"`
				}
				if json.Unmarshal(m.NestedCalls, &nested) == nil {
					for _, c := range nested.Calls {
						if c.Name != "checklist" || c.Status == "error" {
							continue
						}
						if items, ok := parseChecklistPayload(c.Arguments); ok {
							t.applyChecklist(items)
						}
					}
				}
			}
			if pos, ok := positions[m.ToolCallID]; ok && pos.item < len(t.items) && pos.tool < len(t.items[pos.item].tools) {
				t.items[pos.item].tools[pos.tool].running = false
				t.items[pos.item].tools[pos.tool].err = m.IsError
			}
		}
	}
	// A fully completed checklist is no longer a live task and should not
	// reappear when a session is reopened. Incomplete lists still resume so
	// unfinished work remains visible.
	if done, total := checklistCounts(t.checklist); total > 0 && done == total {
		t.applyChecklist(nil)
	}
}

// sessionFileHistory reads a Pi session JSONL file and returns every message
// on the active branch, in order, including the turns a compaction folded out
// of the model context. get_messages only reports the post-compaction context,
// so scrolling up in a reopened session could not reach earlier chat; the file
// still has them all.
func sessionFileHistory(path, leafID string) []json.RawMessage {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	type entry struct {
		Type     string          `json:"type"`
		ID       string          `json:"id"`
		ParentID string          `json:"parentId"`
		Message  json.RawMessage `json:"message"`
	}
	var entries []entry
	byID := map[string]int{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 32*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var e entry
		if json.Unmarshal(line, &e) != nil || e.Type == "" || e.Type == "session" {
			continue
		}
		byID[e.ID] = len(entries)
		entries = append(entries, e)
	}
	if len(entries) == 0 {
		return nil
	}
	// Walk from the active leaf back to the root. The leaf comes from Pi's
	// get_tree; the last line of the file can belong to another branch. Keep
	// only the chain so branches off it are not shown.
	idx := len(entries) - 1
	if leafID != "" {
		if i, ok := byID[leafID]; ok {
			idx = i
		}
	}
	var chain []entry
	seen := map[int]bool{}
	for idx >= 0 && idx < len(entries) && !seen[idx] {
		seen[idx] = true
		e := entries[idx]
		chain = append(chain, e)
		if e.ParentID == "" {
			break
		}
		next, ok := byID[e.ParentID]
		if !ok {
			break
		}
		idx = next
	}
	var out []json.RawMessage
	for i := len(chain) - 1; i >= 0; i-- {
		e := chain[i]
		switch e.Type {
		case "message":
			if len(e.Message) > 0 {
				out = append(out, e.Message)
			}
		case "compaction":
			out = append(out, json.RawMessage(`{"role":"note","content":"上下文已压缩，之前的记录仍可查看"}`))
		}
	}
	return out
}
