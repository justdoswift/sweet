package main

import (
	"encoding/json"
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
