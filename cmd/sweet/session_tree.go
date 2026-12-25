package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

// sweetTreeCommand is the hidden Pi extension command Sweet invokes through
// prompt to call ctx.navigateTree: Pi's RPC surface exposes get_tree/fork but
// not tree navigation itself.
const sweetTreeCommand = "sweet-tree-navigate"

type sessionPickerMode int

const (
	sessionPickerTree sessionPickerMode = iota
	sessionPickerFork
	sessionPickerResume
)

type sessionChoice struct {
	id      string
	text    string // user/custom message text to restore in the editor
	label   string
	prefix  string // tree connector prefix
	user    bool   // a message the user sent, shown in the default /tree view
	active  bool   // on the path from the root to the current leaf
	current bool   // the current leaf itself
	search  string // /resume match text: name, first message, id and path
}

type sessionPicker struct {
	open     bool
	mode     sessionPickerMode
	all      []sessionChoice // every tree row, before the user-message filter
	userOnly bool            // /tree starts on the user's own messages
	items    []sessionChoice
	cursor   int
	scroll   int
	visible  int
	hitRel   map[int]int
	hits     map[int]int
	top      int
	bottom   int
}

type sessionTreeEntry struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Parent    string          `json:"parentId"`
	Timestamp string          `json:"timestamp"`
	Message   *sessionTreeMsg `json:"message"`
	Content   json.RawMessage `json:"content"`
	Summary   string          `json:"summary"`
	Name      string          `json:"name"`
}

type sessionTreeMsg struct {
	Role     string          `json:"role"`
	Content  json.RawMessage `json:"content"`
	ToolName string          `json:"toolName"`
}

type sessionTreeNode struct {
	Entry    sessionTreeEntry  `json:"entry"`
	Children []sessionTreeNode `json:"children"`
	Label    string            `json:"label"`
}

type sessionTreeResponse struct {
	Tree   []sessionTreeNode `json:"tree"`
	LeafID *string           `json:"leafId"`
}

// sessionTreeParts extracts conversational text, tool-call names and image
// count from a Pi message content value (string or block list).
func sessionTreeParts(raw json.RawMessage) (text string, tools []string, images int) {
	if len(raw) == 0 {
		return
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil, 0
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return
	}
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		case "toolCall":
			if b.Name != "" {
				tools = append(tools, b.Name)
			}
		case "image":
			images++
		}
	}
	return strings.Join(parts, "\n"), tools, images
}

// sessionTreeClock formats an entry timestamp into a short local marker so a
// user can pick the message they remember sending.
func sessionTreeClock(ts string) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return ""
	}
	return "[" + t.Local().Format("01-02 15:04") + "]"
}

func sessionTreePreview(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	if maxRunes > 0 {
		r := []rune(s)
		if len(r) > maxRunes {
			return string(r[:maxRunes-1]) + "…"
		}
	}
	return s
}

// sessionTreeLabel builds a row's display label and the text to put back in
// the editor for user/custom messages.
func sessionTreeLabel(e sessionTreeEntry) (label, editorText string, ok bool) {
	switch e.Type {
	case "message":
		if e.Message == nil || e.Message.Role == "system" {
			return "", "", false
		}
		text, tools, images := sessionTreeParts(e.Message.Content)
		preview := sessionTreePreview(text, 64)
		switch e.Message.Role {
		case "user":
			if preview == "" && images > 0 {
				preview = fmt.Sprintf("%d 张图片", images)
			}
			return "你 · " + preview, text, true
		case "assistant":
			if preview == "" && len(tools) > 0 {
				preview = "调用 " + strings.Join(tools, "、")
			}
			if preview == "" {
				preview = "（无文本）"
			}
			return "助手 · " + preview, "", true
		case "toolResult":
			name := e.Message.ToolName
			if name == "" {
				name = "工具结果"
			}
			if preview == "" {
				return name, "", true
			}
			return name + " · " + preview, "", true
		case "custom":
			return "自定义消息 · " + preview, "", true
		default:
			return e.Message.Role + " · " + preview, "", true
		}
	case "custom_message":
		text, _, _ := sessionTreeParts(e.Content)
		return "扩展消息 · " + sessionTreePreview(text, 64), text, true
	case "compaction":
		return "压缩摘要 · " + sessionTreePreview(e.Summary, 64), "", true
	case "branch_summary":
		return "分支摘要 · " + sessionTreePreview(e.Summary, 64), "", true
	}
	return "", "", false
}

func filterSessionTree(nodes []sessionTreeNode) []sessionTreeNode {
	var out []sessionTreeNode
	for _, n := range nodes {
		if _, _, ok := sessionTreeLabel(n.Entry); ok {
			n.Children = filterSessionTree(n.Children)
			out = append(out, n)
		} else {
			out = append(out, filterSessionTree(n.Children)...)
		}
	}
	return out
}

// parseSessionTreeChoices turns Pi's get_tree response into the flattened
// sessionPick rows: metadata-only nodes are hidden and their visible children
// are promoted, while the active path is marked from the response leaf.
func parseSessionTreeChoices(raw json.RawMessage) []sessionChoice {
	var data sessionTreeResponse
	if json.Unmarshal(raw, &data) != nil {
		return nil
	}
	parent := map[string]string{}
	var collect func([]sessionTreeNode)
	collect = func(nodes []sessionTreeNode) {
		for _, n := range nodes {
			parent[n.Entry.ID] = n.Entry.Parent
			collect(n.Children)
		}
	}
	collect(data.Tree)
	leaf := ""
	if data.LeafID != nil {
		leaf = *data.LeafID
	}
	active := map[string]bool{}
	for id := leaf; id != ""; {
		active[id] = true
		id = parent[id]
	}

	visible := filterSessionTree(data.Tree)
	var out []sessionChoice
	var walk func([]sessionTreeNode, string, bool)
	walk = func(nodes []sessionTreeNode, prefix string, connectors bool) {
		for i, n := range nodes {
			last := i == len(nodes)-1
			branch, childPrefix := "", prefix
			if connectors {
				if last {
					branch, childPrefix = "└─ ", prefix+"   "
				} else {
					branch, childPrefix = "├─ ", prefix+"│  "
				}
			}
			label, editorText, ok := sessionTreeLabel(n.Entry)
			if !ok {
				continue
			}
			if n.Label != "" {
				label = "[" + n.Label + "] " + label
			}
			if clock := sessionTreeClock(n.Entry.Timestamp); clock != "" {
				label = clock + " " + label
			}
			isUser := n.Entry.Type == "message" && n.Entry.Message != nil && n.Entry.Message.Role == "user"
			out = append(out, sessionChoice{
				id: n.Entry.ID, text: editorText, label: label,
				prefix: prefix + branch, user: isUser,
				active: active[n.Entry.ID], current: n.Entry.ID == leaf,
			})
			// A single-child chain continues its parent's line without adding
			// an indent level, so a long linear session never pushes labels
			// past the panel edge; only branch points open a new gutter.
			walk(n.Children, childPrefix, len(n.Children) > 1)
		}
	}
	walk(visible, "", len(visible) > 1)
	return out
}

// parseForkChoices turns Pi's get_fork_messages response into rows, newest
// first so the most recent prompt is one Enter away.
func parseForkChoices(raw json.RawMessage) []sessionChoice {
	var data struct {
		Messages []struct {
			EntryID string `json:"entryId"`
			Text    string `json:"text"`
		} `json:"messages"`
	}
	if json.Unmarshal(raw, &data) != nil {
		return nil
	}
	var out []sessionChoice
	for i := len(data.Messages) - 1; i >= 0; i-- {
		m := data.Messages[i]
		if m.EntryID == "" {
			continue
		}
		preview := sessionTreePreview(m.Text, 64)
		if preview == "" {
			preview = "（空消息）"
		}
		out = append(out, sessionChoice{id: m.EntryID, text: m.Text, label: preview})
	}
	return out
}

// sessionPickerItems filters the tree to the user's own messages when
// requested. Fork rows keep every historical user prompt as supplied.
func sessionPickerItems(all []sessionChoice, userOnly bool) []sessionChoice {
	if !userOnly {
		return append([]sessionChoice(nil), all...)
	}
	var out []sessionChoice
	for _, c := range all {
		if c.user {
			out = append(out, c)
		}
	}
	return out
}

func (t *tui) openSessionPicker(mode sessionPickerMode, items []sessionChoice) {
	t.picker.open = false
	t.checklistOpen = false
	t.subagentOpen = false
	t.statsOpen = false
	p := sessionPicker{open: true, mode: mode, all: append([]sessionChoice(nil), items...)}
	if mode == sessionPickerTree {
		p.userOnly = true
		p.items = sessionPickerItems(p.all, true)
		if len(p.items) == 0 {
			p.userOnly = false
			p.items = append([]sessionChoice(nil), p.all...)
		}
	} else {
		p.items = append([]sessionChoice(nil), p.all...)
	}
	if len(p.items) > 0 {
		if mode == sessionPickerTree {
			// Start on the current leaf if it is shown, otherwise on the
			// nearest active user message (the last active row in DFS order).
			found := false
			for i, c := range p.items {
				if c.current {
					p.cursor, found = i, true
					break
				}
			}
			if !found {
				for i, c := range p.items {
					if c.active {
						p.cursor = i
					}
				}
			}
		}
	}
	t.sessionPicker = p
}

func (t *tui) closeSessionPicker() {
	t.sessionPicker.open = false
}

// sessionPickerTopReset clears the panel's screen coordinates before a
// frame is built; sessionPickerLines fills the relative hits again.
func (t *tui) sessionPickerTopReset() {
	t.sessionPicker.top, t.sessionPicker.bottom = 0, 0
	t.sessionPicker.hits = nil
}

// toggleTreeFilter switches /tree between the user's own messages and the
// complete tree, keeping the selected entry when it remains visible.
func (t *tui) toggleTreeFilter() {
	p := &t.sessionPicker
	if p.mode != sessionPickerTree || len(p.all) == 0 {
		return
	}
	keep := ""
	if p.cursor >= 0 && p.cursor < len(p.items) {
		keep = p.items[p.cursor].id
	}
	next := sessionPickerItems(p.all, !p.userOnly)
	if len(next) == 0 {
		return
	}
	p.userOnly = !p.userOnly
	p.items = next
	p.scroll = 0
	for i, c := range p.items {
		if c.id == keep {
			p.cursor = i
			return
		}
	}
	found := false
	for i, c := range p.items {
		if c.current || c.active {
			p.cursor, found = i, true
		}
		if c.current {
			return
		}
	}
	if !found {
		p.cursor = len(p.items) - 1
	}
	t.clampSessionPicker()
}

func (t *tui) clampSessionPicker() {
	p := &t.sessionPicker
	if len(p.items) == 0 {
		p.open = false
		return
	}
	if p.cursor < 0 {
		p.cursor = 0
	}
	if p.cursor >= len(p.items) {
		p.cursor = len(p.items) - 1
	}
}

func (t *tui) onSessionPickerKey(k keyEvent) {
	p := &t.sessionPicker
	step := p.visible
	if step < 1 {
		step = 1
	}
	switch k.kind {
	case keyEsc, keyCtrlC:
		p.open = false
	case keyUp:
		p.cursor--
	case keyDown:
		p.cursor++
	case keyPgUp:
		p.cursor -= step
	case keyPgDn:
		p.cursor += step
	case keyHome:
		p.cursor = 0
	case keyEnd:
		p.cursor = len(p.items) - 1
	case keyTab:
		if p.mode == sessionPickerTree {
			t.toggleTreeFilter()
		}
		return
	case keyEnter:
		t.chooseSessionPicker()
		return
	default:
		return
	}
	t.clampSessionPicker()
}

func (t *tui) onSessionPickerMouse(k keyEvent) bool {
	if !t.sessionPicker.open {
		return false
	}
	if k.release {
		return true
	}
	p := &t.sessionPicker
	switch k.button {
	case 64:
		p.cursor--
		t.clampSessionPicker()
	case 65:
		p.cursor++
		t.clampSessionPicker()
	case 0:
		if k.y < p.top || k.y > p.bottom {
			p.open = false
			return true
		}
		if idx, ok := p.hits[k.y]; ok && idx >= 0 && idx < len(p.items) {
			p.cursor = idx
			t.chooseSessionPicker()
		}
	}
	return true
}

// chooseSessionPicker runs the picked action: fork creates a new session
// through Pi RPC; tree navigation asks the hidden Pi extension to move the
// leaf, which reports success by emitting set_editor_text.
func (t *tui) chooseSessionPicker() {
	p := &t.sessionPicker
	if !p.open || len(p.items) == 0 {
		return
	}
	t.clampSessionPicker()
	choice := p.items[p.cursor]
	mode := p.mode
	p.open = false
	if t.busy || t.compacting {
		t.addSlashNote("请等待当前回合结束后再操作会话分支")
		return
	}
	switch mode {
	case sessionPickerResume:
		t.switchResumeChoice(choice)
	case sessionPickerFork:
		t.callSlash("fork", map[string]any{"type": "fork", "entryId": choice.id}, 30*time.Second, "")
	case sessionPickerTree:
		t.treeNavReady = false
		t.treeNavText = ""
		t.callSlash("tree-nav", map[string]any{
			"type":    "prompt",
			"message": "/" + sweetTreeCommand + " " + choice.id,
		}, 30*time.Second, "")
	}
}

func (t *tui) sessionPickerLines(w, maxH int) []sweet.Line {
	p := &t.sessionPicker
	if !p.open || len(p.items) == 0 {
		return nil
	}
	inner := w - 2
	if inner < 24 || maxH < 7 {
		p.open = false
		return nil
	}
	usable := inner - 2
	border := func(left, right string) sweet.Line {
		return sweet.Line{{Text: left + strings.Repeat("─", inner) + right, Style: "2"}}
	}
	out := []sweet.Line{border("╭", "╮")}
	addRow := func(line sweet.Line) {
		line = clipLine(line, usable)
		row := sweet.Line{{Text: "│", Style: "2"}, {Text: " "}}
		row = append(row, line...)
		if pad := usable - spansWidth(line); pad > 0 {
			row = append(row, sweet.Span{Text: strings.Repeat(" ", pad)})
		}
		row = append(row, sweet.Span{Text: " "}, sweet.Span{Text: "│", Style: "2"})
		out = append(out, row)
	}
	addHeader := func(title, right string) {
		rightW := sweet.DisplayWidth(right)
		avail := usable - rightW - 2
		if avail < 1 {
			avail = 1
		}
		title = fitText(title, avail)
		spans := sweet.Line{{Text: title, Style: "1"}}
		if right != "" {
			if gap := usable - sweet.DisplayWidth(title) - rightW; gap >= 1 {
				spans = append(spans, sweet.Span{Text: strings.Repeat(" ", gap)}, sweet.Span{Text: right, Style: "2"})
			}
		}
		addRow(spans)
	}

	t.clampSessionPicker()
	title := "会话树"
	hint := "↑↓ 选择 · Enter 切换分支 · Esc 关闭"
	if p.mode == sessionPickerTree {
		if p.userOnly {
			title = "会话树 · 只看我的消息"
			hint = "↑↓ 选择 · Tab 完整树 · Enter 切换 · Esc 关闭"
		} else {
			title = "会话树 · 完整树"
			hint = "↑↓ 选择 · Tab 只看我的消息 · Enter 切换 · Esc 关闭"
		}
	} else if p.mode == sessionPickerFork {
		title = "从历史消息创建分支"
		hint = "↑↓ 选择 · Enter 创建分支 · Esc 关闭"
	} else if p.mode == sessionPickerResume {
		title = "恢复历史会话"
		hint = "↑↓ 选择 · Enter 恢复 · Esc 关闭"
	}
	addHeader(title, fmt.Sprintf("%d/%d", p.cursor+1, len(p.items)))
	out = append(out, border("├", "┤"))

	maxRows := maxH - 6
	if maxRows < 1 {
		maxRows = 1
	}
	visible := len(p.items)
	if visible > maxRows {
		visible = maxRows
	}
	p.visible = visible
	if p.cursor < p.scroll {
		p.scroll = p.cursor
	}
	if p.cursor >= p.scroll+visible {
		p.scroll = p.cursor - visible + 1
	}
	if maxScroll := len(p.items) - visible; p.scroll > maxScroll {
		p.scroll = maxScroll
	}
	if p.scroll < 0 {
		p.scroll = 0
	}
	p.hitRel = map[int]int{}
	for i := p.scroll; i < p.scroll+visible && i < len(p.items); i++ {
		c := p.items[i]
		selected := i == p.cursor
		lead, leadStyle, textStyle := "  ", "2", ""
		if selected {
			lead, leadStyle, textStyle = "▸ ", "1", "1"
		}
		line := sweet.Line{{Text: lead, Style: leadStyle}}
		if p.mode == sessionPickerTree {
			prefix := c.prefix
			if max := usable / 2; max > 0 && sweet.DisplayWidth(prefix) > max {
				prefix = fitText(prefix, max)
			}
			line = append(line, sweet.Span{Text: prefix, Style: "2"})
		}
		if c.current {
			line = append(line, sweet.Span{Text: "● ", Style: "1"})
		} else if p.mode == sessionPickerTree && c.active {
			line = append(line, sweet.Span{Text: "• ", Style: "2"})
		}
		line = append(line, sweet.Span{Text: c.label, Style: textStyle})
		rel := len(out)
		addRow(line)
		p.hitRel[rel] = i
	}
	out = append(out, border("├", "┤"))
	addRow(sweet.Line{{Text: fitText(hint, usable), Style: "2"}})
	out = append(out, border("╰", "╯"))
	return out
}

// sessionReload rebuilds the transcript after a tree move or fork, then
// leaves text in the editor ready to send.
func (t *tui) sessionReload(text, note string) {
	t.resetSessionView()
	t.loadState()
	t.setSessionDraft(text)
	if note != "" {
		t.addSlashNote(note)
	}
}

func (t *tui) setSessionDraft(text string) {
	t.input = []rune(text)
	t.cursor = len(t.input)
	t.images = nil
	t.histIdx = len(t.history)
	t.slashInputChanged()
}
