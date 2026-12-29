package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"strings"

	"github.com/justdoswift/sweet/sweet"
)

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

type historyBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type historyCallPos struct{ item, tool int }

// historyRestorer replays saved Pi messages one at a time so a large session
// file never has to be held in memory as raw JSON. It keeps the tool-call
// positions needed to attach later toolResult entries.
type historyRestorer struct {
	t          *tui
	positions  map[string]historyCallPos
	sinceSpill int
	quiet      bool
}

func newHistoryRestorer(t *tui) *historyRestorer {
	return &historyRestorer{t: t, positions: map[string]historyCallPos{}}
}

func parseHistoryContent(raw json.RawMessage) (string, int, []toolCall) {
	if len(raw) == 0 {
		return "", 0, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text, 0, nil
	}
	var blocks []historyBlock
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

func (h *historyRestorer) feed(rm json.RawMessage) {
	t := h.t
	if !h.quiet && transcriptSpillBudget > 0 {
		h.sinceSpill += len(rm)
		if h.sinceSpill >= transcriptSpillBudget/4 {
			h.sinceSpill = 0
			t.maybeSpillTranscript()
		}
	}
	m, ok := scanHistoryMessage(rm)
	if !ok {
		m = historyMessage{}
		if json.Unmarshal(rm, &m) != nil {
			return
		}
	}
	switch m.Role {
	case "note":
		text, _, _ := parseHistoryContent(m.Content)
		if text = strings.TrimSpace(text); text != "" {
			t.items = append(t.items, item{kind: itemNote, text: text})
		}
	case "user":
		text, images, _ := parseHistoryContent(m.Content)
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
		text, _, calls := parseHistoryContent(m.Content)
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
					h.positions[c.toolID] = historyCallPos{idx, baseTool + j}
				}
			}
		}
		if !h.quiet && m.StopReason == "stop" && len(calls) == 0 {
			// Mirror a live normal finish: an omitted final checklist write
			// must not come back as unfinished work after reopening.
			t.completeChecklist()
		}
		if !h.quiet && m.Usage != nil && m.Usage.TotalTokens > 0 {
			t.tokens = m.Usage.TotalTokens
		}
		if !h.quiet && m.StopReason != "aborted" && m.StopReason != "error" {
			if n := contextTokenCount(m.Usage); n > 0 {
				t.contextTokens = n
				t.contextKnown = true
			}
		}
	case "toolResult":
		if !h.quiet && m.ToolName == "checklist" && !m.IsError {
			if items, ok := parseChecklistPayload(m.Details); ok {
				t.applyChecklist(items)
			}
		}
		// In Sweet's default codemode environment the checklist is a nested
		// call recorded on the parent tool result's nestedCalls list.
		if !h.quiet && len(m.NestedCalls) > 0 && !m.IsError {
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
		if pos, ok := h.positions[m.ToolCallID]; ok && pos.item < len(t.items) && pos.tool < len(t.items[pos.item].tools) {
			tc := &t.items[pos.item].tools[pos.tool]
			tc.running = false
			tc.err = m.IsError
			if tc.name == "subagent" && len(m.Details) > 0 {
				// Settle the children from the saved result: without this a
				// restored transcript kept every child at the "running" status
				// the call started with, including ones that finished or
				// timed out.
				wrapped, err := json.Marshal(map[string]json.RawMessage{"details": m.Details})
				if err == nil {
					tc.finishSubagentCall(wrapped)
				}
			}
		}
	}
}

func (h *historyRestorer) finish() {
	t := h.t
	// A fully completed checklist is no longer a live task and should not
	// reappear when a session is reopened. Incomplete lists still resume so
	// unfinished work remains visible.
	if done, total := checklistCounts(t.checklist); !h.quiet && total > 0 && done == total {
		t.applyChecklist(nil)
	}
	if !h.quiet {
		t.maybeSpillTranscript()
	}
}

// restoreHistory replays a saved Pi conversation into the transcript so
// sweet --continue and sweet --session <id> reopen with the old chat visible.
// Thinking stays hidden, tool calls collapse to the same summary rows as a
// live turn.
func (t *tui) restoreHistory(raw []json.RawMessage) {
	h := newHistoryRestorer(t)
	for _, rm := range raw {
		h.feed(rm)
	}
	h.finish()
}

type sessionFileMeta struct {
	typ      string
	role     string
	parentID string
	offset   int64
	length   int64
}

func scanSessionFile(f *os.File) ([]sessionFileMeta, map[string]int) {
	var entries []sessionFileMeta
	byID := map[string]int{}
	reader := bufio.NewReaderSize(f, 256*1024)
	var offset int64
	var headBuf [512]byte
	for {
		lineLen := int64(0)
		headLen := 0
		var readErr error
		for {
			frag, err := reader.ReadSlice('\n')
			if len(frag) > 0 {
				if headLen < len(headBuf) {
					n := copy(headBuf[headLen:], frag)
					headLen += n
				}
				lineLen += int64(len(frag))
			}
			if err == bufio.ErrBufferFull {
				continue
			}
			readErr = err
			break
		}
		if lineLen > 0 {
			trimmed := bytes.TrimSpace(headBuf[:headLen])
			if len(trimmed) > 0 {
				var e struct {
					Type     string `json:"type"`
					ID       string `json:"id"`
					ParentID string `json:"parentId"`
				}
				parsed := false
				if typ, id, parentID, ok := parseSessionMetaPrefix(trimmed); ok {
					e.Type, e.ID, e.ParentID = typ, id, parentID
					parsed = true
				} else if lineLen <= int64(len(headBuf)) {
					parsed = json.Unmarshal(trimmed, &e) == nil
				} else {
					full := make([]byte, int(lineLen))
					if n, err := f.ReadAt(full, offset); err == nil || n == len(full) {
						parsed = json.Unmarshal(bytes.TrimSpace(full[:n]), &e) == nil
					}
				}
				if parsed && e.Type != "" && e.Type != "session" {
					role := ""
					if e.Type == "message" {
						role = parseMessageRolePrefix(headBuf[:headLen])
					}
					byID[e.ID] = len(entries)
					entries = append(entries, sessionFileMeta{typ: e.Type, role: role, parentID: e.ParentID, offset: offset, length: lineLen})
				}
			}
			offset += lineLen
		}
		if readErr != nil {
			break
		}
	}
	return entries, byID
}

func activeSessionChain(entries []sessionFileMeta, byID map[string]int, leafID string) []int {
	if len(entries) == 0 {
		return nil
	}
	idx := len(entries) - 1
	if leafID != "" {
		if i, ok := byID[leafID]; ok {
			idx = i
		}
	}
	var rev []int
	seen := map[int]bool{}
	for idx >= 0 && idx < len(entries) && !seen[idx] {
		seen[idx] = true
		rev = append(rev, idx)
		parentID := entries[idx].parentID
		if parentID == "" {
			break
		}
		next, ok := byID[parentID]
		if !ok {
			break
		}
		idx = next
	}
	chain := make([]int, 0, len(rev))
	for i := len(rev) - 1; i >= 0; i-- {
		chain = append(chain, rev[i])
	}
	return chain
}

func readSessionEntry(f *os.File, e sessionFileMeta, buf []byte) (json.RawMessage, []byte, bool) {
	if e.length <= 0 {
		return nil, buf, false
	}
	if cap(buf) < int(e.length) {
		buf = make([]byte, e.length)
	}
	buf = buf[:e.length]
	n, err := f.ReadAt(buf, e.offset)
	if err != nil && n <= 0 {
		return nil, buf, false
	}
	if e.typ == "compaction" {
		return json.RawMessage(`{"role":"note","content":"上下文已压缩，之前的记录仍可查看"}`), buf, true
	}
	raw := bytes.TrimSpace(buf[:n])
	msg, ok := topLevelMessageValue(raw)
	if !ok {
		var line struct {
			Message json.RawMessage `json:"message"`
		}
		if json.Unmarshal(raw, &line) != nil {
			return nil, buf, false
		}
		msg = line.Message
	}
	if len(msg) == 0 {
		return nil, buf, false
	}
	return msg, buf, true
}

// streamSessionFileHistory reads a Pi session JSONL file and calls fn for
// every message on the active branch, in order, including the turns a
// compaction folded out of the model context. It scans the file twice—first
// for lightweight entry metadata and offsets, then for the chain's messages—
// so memory use stays proportional to the active branch rather than the whole
// file size. It returns the number of messages fed.
func streamSessionFileHistory(path, leafID string, fn func(json.RawMessage)) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	entries, byID := scanSessionFile(f)
	if len(entries) == 0 {
		return 0
	}
	chain := activeSessionChain(entries, byID, leafID)
	count := 0
	var buf []byte
	for _, idx := range chain {
		e := entries[idx]
		if e.typ != "message" && e.typ != "compaction" {
			continue
		}
		msg, next, ok := readSessionEntry(f, e, buf)
		buf = next
		if !ok {
			continue
		}
		fn(msg)
		count++
	}
	return count
}

// sessionFileHistory collects streamSessionFileHistory's messages into a
// slice. Loading uses streamSessionFileHistory directly; this helper remains
// for tests and small callers.
func sessionFileHistory(path, leafID string) []json.RawMessage {
	var out []json.RawMessage
	streamSessionFileHistory(path, leafID, func(raw json.RawMessage) {
		out = append(out, append(json.RawMessage(nil), raw...))
	})
	return out
}
