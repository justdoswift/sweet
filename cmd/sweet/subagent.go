package main

import (
	"fmt"
	"strings"

	"github.com/justdoswift/sweet/sweet"
)

// subagentView is one subagent rendered in the panel. It is rebuilt from the
// live tool calls each frame so running child progress stays current.
type subagentView struct {
	child     subagentChild
	status    string
	elapsedMs int64
}

func subagentDisplayName(c subagentChild) string {
	if name := strings.TrimSpace(c.Agent); name != "" {
		return name
	}
	if label := strings.TrimSpace(c.Label); label != "" {
		return label
	}
	return "子代理"
}

func subagentEffectiveStatus(c subagentChild, tc toolCall) string {
	status := strings.TrimSpace(c.Status)
	if status == "" {
		status = strings.TrimSpace(c.State)
	}
	if status == "running" || status == "started" || status == "queued" {
		// A child's last progress snapshot only says it was running then.
		// Once the call has ended, that status is stale: settle it from the
		// result the call carried, so a finished or timed-out child does not
		// keep reading as running.
		if tc.running {
			return status
		}
		if c.Error != "" || (c.ExitCode != nil && *c.ExitCode != 0) || tc.err {
			return "failed"
		}
		return "completed"
	}
	if status != "" {
		return status
	}
	if c.Error != "" || (c.ExitCode != nil && *c.ExitCode != 0) {
		return "failed"
	}
	if tc.running {
		return "running"
	}
	if tc.err {
		return "failed"
	}
	return "completed"
}

func subagentStatusVisual(status string) (marker, markerStyle, label, labelStyle string) {
	switch status {
	case "running", "started":
		return "●", "36", "运行中", "36"
	case "queued":
		return "○", "2", "排队中", "2"
	case "failed", "error":
		return "✗", "31", "失败", "31"
	case "cancelled":
		return "–", "33", "已取消", "33"
	case "completed", "complete":
		return "✓", "32", "已完成", "2"
	}
	return "·", "2", subagentStatusLabel(status), "2"
}

func (t *tui) subagentViews() []subagentView {
	var views []subagentView
	for i := range t.items {
		it := &t.items[i]
		if it.kind != itemToolGroup {
			continue
		}
		for j := range it.tools {
			tc := &it.tools[j]
			if tc.name != "subagent" && len(tc.subagents) == 0 {
				continue
			}
			if len(tc.subagents) == 0 {
				c := subagentChild{Task: oneLinePreview(tc.args)}
				views = append(views, subagentView{
					child: c, status: subagentEffectiveStatus(c, *tc),
					elapsedMs: subagentElapsed(c, *tc),
				})
				continue
			}
			for _, c := range tc.subagents {
				views = append(views, subagentView{
					child: c, status: subagentEffectiveStatus(c, *tc),
					elapsedMs: subagentElapsed(c, *tc),
				})
			}
		}
	}
	return views
}

func (t *tui) openSubagentPanel() {
	if len(t.subagentViews()) == 0 {
		return
	}
	t.subagentOpen = true
	t.subagentDetail = false
	t.subagentSelected = 0
	t.subagentScroll = 0
	t.subagentDetailScroll = 0
	t.picker.open = false
	t.checklistOpen = false
	t.statsOpen = false
}

func (t *tui) closeSubagentPanel() {
	t.subagentOpen = false
	t.subagentDetail = false
}

func (t *tui) clampSubagentSelection(n int) {
	if n <= 0 {
		t.subagentSelected = 0
		t.subagentScroll = 0
		return
	}
	if t.subagentSelected < 0 {
		t.subagentSelected = 0
	}
	if t.subagentSelected >= n {
		t.subagentSelected = n - 1
	}
	visible := t.subagentVisible
	if visible < 1 {
		visible = 1
	}
	if t.subagentSelected < t.subagentScroll {
		t.subagentScroll = t.subagentSelected
	}
	if t.subagentSelected >= t.subagentScroll+visible {
		t.subagentScroll = t.subagentSelected - visible + 1
	}
	maxScroll := n - visible
	if maxScroll < 0 {
		maxScroll = 0
	}
	if t.subagentScroll > maxScroll {
		t.subagentScroll = maxScroll
	}
	if t.subagentScroll < 0 {
		t.subagentScroll = 0
	}
}

func (t *tui) clampSubagentDetailScroll() {
	maxScroll := t.subagentDetailTotal - t.subagentDetailVisible
	if maxScroll < 0 {
		maxScroll = 0
	}
	if t.subagentDetailScroll > maxScroll {
		t.subagentDetailScroll = maxScroll
	}
	if t.subagentDetailScroll < 0 {
		t.subagentDetailScroll = 0
	}
}

func (t *tui) onSubagentKey(k keyEvent) {
	views := t.subagentViews()
	if len(views) == 0 {
		t.closeSubagentPanel()
		return
	}
	if t.subagentDetail {
		step := t.subagentDetailVisible
		if step < 1 {
			step = 1
		}
		switch k.kind {
		case keyEsc, keyLeft, keyBackspace:
			t.subagentDetail = false
			t.subagentDetailScroll = 0
			return
		case keyCtrlC:
			t.closeSubagentPanel()
			return
		case keyUp:
			t.subagentDetailScroll--
		case keyDown:
			t.subagentDetailScroll++
		case keyPgUp:
			t.subagentDetailScroll -= step
		case keyPgDn:
			t.subagentDetailScroll += step
		case keyHome:
			t.subagentDetailScroll = 0
		case keyEnd:
			t.subagentDetailScroll = t.subagentDetailTotal
		default:
			return
		}
		t.clampSubagentDetailScroll()
		return
	}
	step := t.subagentVisible
	if step < 1 {
		step = 1
	}
	switch k.kind {
	case keyEsc, keyCtrlC:
		t.closeSubagentPanel()
		return
	case keyUp:
		t.subagentSelected--
	case keyDown:
		t.subagentSelected++
	case keyPgUp:
		t.subagentSelected -= step
	case keyPgDn:
		t.subagentSelected += step
	case keyHome:
		t.subagentSelected = 0
	case keyEnd:
		t.subagentSelected = len(views) - 1
	case keyEnter, keyRight, keyTab:
		t.clampSubagentSelection(len(views))
		t.subagentDetail = true
		t.subagentDetailScroll = 0
		return
	default:
		return
	}
	t.clampSubagentSelection(len(views))
}

// onSubagentMouse consumes mouse events while the subagent panel is open.
func (t *tui) onSubagentMouse(k keyEvent) bool {
	if !t.subagentOpen {
		return false
	}
	if k.release {
		return true
	}
	views := t.subagentViews()
	if len(views) == 0 {
		t.closeSubagentPanel()
		return true
	}
	switch k.button {
	case 64:
		if t.subagentDetail {
			t.subagentDetailScroll--
			t.clampSubagentDetailScroll()
		} else {
			t.subagentSelected--
			t.clampSubagentSelection(len(views))
		}
	case 65:
		if t.subagentDetail {
			t.subagentDetailScroll++
			t.clampSubagentDetailScroll()
		} else {
			t.subagentSelected++
			t.clampSubagentSelection(len(views))
		}
	case 0:
		if k.y < t.subagentTop || k.y > t.subagentBottom {
			t.closeSubagentPanel()
			return true
		}
		if !t.subagentDetail {
			if idx, ok := t.subagentHits[k.y]; ok && idx >= 0 && idx < len(views) {
				t.subagentSelected = idx
				t.subagentDetail = true
				t.subagentDetailScroll = 0
			}
		}
	}
	return true
}

func (t *tui) subagentListRow(v subagentView, selected bool, usable int) []sweet.Line {
	marker, markerStyle, statusLabel, statusStyle := subagentStatusVisual(v.status)
	lead, leadStyle, nameStyle := "  ", "2", ""
	if selected {
		lead, leadStyle, nameStyle = "▸ ", "1", "1"
	}
	line := sweet.Line{
		{Text: lead, Style: leadStyle},
		{Text: marker + " ", Style: markerStyle},
		{Text: subagentDisplayName(v.child), Style: nameStyle},
		{Text: "  "},
		{Text: statusLabel, Style: statusStyle},
	}
	var parts []string
	if v.child.ToolCount > 0 {
		parts = append(parts, fmt.Sprintf("%d 个工具", v.child.ToolCount))
	}
	if tok := childTokens(v.child); tok > 0 {
		parts = append(parts, formatTokens(tok))
	}
	if v.elapsedMs > 0 {
		parts = append(parts, formatElapsedMs(v.elapsedMs))
	}
	if len(parts) > 0 {
		line = append(line, sweet.Span{Text: " · " + strings.Join(parts, " · "), Style: "2"})
	}
	task := oneLinePreview(v.child.Task)
	if task == "" {
		task = "（未提供任务说明）"
	}
	return []sweet.Line{
		clipLine(line, usable),
		clipLine(sweet.Line{{Text: "    " + task, Style: "2"}}, usable),
	}
}

func (t *tui) subagentDetailRows(v subagentView, width int) []sweet.Line {
	c := v.child
	var out []sweet.Line
	appendField := func(labelName, value, style string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		labelStyle := "2"
		if style == "31" {
			labelStyle = "31"
		}
		prefixText := "  " + labelName + "  "
		prefix := []sweet.Span{{Text: prefixText, Style: labelStyle}}
		cont := []sweet.Span{{Text: strings.Repeat(" ", sweet.DisplayWidth(prefixText)), Style: labelStyle}}
		out = append(out, sweet.WrapText(value, prefix, cont, width, style)...)
	}
	marker, markerStyle, statusLabel, statusStyle := subagentStatusVisual(v.status)
	statusLine := sweet.Line{
		{Text: "  状态  ", Style: "2"},
		{Text: marker + " ", Style: markerStyle},
		{Text: statusLabel, Style: statusStyle},
	}
	if c.ExitCode != nil && *c.ExitCode != 0 {
		statusLine = append(statusLine, sweet.Span{Text: fmt.Sprintf("（退出码 %d）", *c.ExitCode), Style: "31"})
	}
	out = append(out, statusLine)
	task := strings.TrimSpace(c.Task)
	if task == "" {
		task = "（未提供任务说明）"
	}
	appendField("任务", task, "")
	if c.Model != "" {
		appendField("模型", c.Model, "")
	}
	if think := childThinking(c); think != "" {
		appendField("思考强度", levelName(think), "")
	}
	var metrics []string
	if c.ToolCount > 0 {
		metrics = append(metrics, fmt.Sprintf("工具 %d 个", c.ToolCount))
	}
	if tok := childTokens(c); tok > 0 {
		metrics = append(metrics, formatTokens(tok))
	}
	if v.elapsedMs > 0 {
		metrics = append(metrics, fmt.Sprintf("耗时 %s", formatElapsedMs(v.elapsedMs)))
	}
	if len(metrics) > 0 {
		out = append(out, sweet.Line{
			{Text: "  指标  ", Style: "2"},
			{Text: strings.Join(metrics, " · ")},
		})
	}
	if u := c.Usage; u != nil {
		var parts []string
		if u.Input > 0 {
			parts = append(parts, fmt.Sprintf("输入 %s", formatCount(u.Input)))
		}
		if u.Output > 0 {
			parts = append(parts, fmt.Sprintf("输出 %s", formatCount(u.Output)))
		}
		if cache := u.CacheRead + u.CacheWrite; cache > 0 {
			parts = append(parts, fmt.Sprintf("缓存 %s", formatCount(cache)))
		}
		if u.Turns > 0 {
			parts = append(parts, fmt.Sprintf("%d 轮", u.Turns))
		}
		if len(parts) > 0 {
			out = append(out, sweet.Line{
				{Text: "  用量  ", Style: "2"},
				{Text: strings.Join(parts, " · ")},
			})
		}
	}
	if len(c.RecentTools) > 0 {
		appendField("最近工具", strings.Join(c.RecentTools, " · "), "")
	}
	if c.Error != "" {
		appendField("错误", c.Error, "31")
	}
	if c.Output != "" {
		appendField("输出", c.Output, "")
	} else if len(c.RecentOutput) > 0 {
		appendField("最近输出", strings.Join(c.RecentOutput, "\n"), "")
	} else if c.Error == "" {
		state := "等待输出…"
		if v.status == "completed" || v.status == "complete" || v.status == "failed" || v.status == "error" {
			state = "（无输出）"
		}
		appendField("输出", state, "2")
	}
	return out
}

// subagentLines renders the subagent list or detail panel above the composer.
func (t *tui) subagentLines(w, maxH int) []sweet.Line {
	if !t.subagentOpen {
		return nil
	}
	views := t.subagentViews()
	if len(views) == 0 {
		t.closeSubagentPanel()
		return nil
	}
	inner := w - 2
	if inner < 24 || maxH < 7 {
		t.closeSubagentPanel()
		return nil
	}
	usable := inner - 2
	t.subagentHitRel = map[int]int{}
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

	if t.subagentDetail {
		sel := t.subagentSelected
		if sel < 0 {
			sel = 0
		}
		if sel >= len(views) {
			sel = len(views) - 1
		}
		t.subagentSelected = sel
		v := views[sel]
		addHeader("子代理 / "+subagentDisplayName(v.child), fmt.Sprintf("%d/%d", sel+1, len(views)))
		out = append(out, border("├", "┤"))
		content := t.subagentDetailRows(v, usable)
		maxLines := maxH - 5
		if maxLines < 1 {
			maxLines = 1
		}
		total := len(content)
		visible := total
		if visible > maxLines {
			visible = maxLines
		}
		t.subagentDetailTotal = total
		t.subagentDetailVisible = visible
		t.clampSubagentDetailScroll()
		start := t.subagentDetailScroll
		for i := start; i < start+visible && i < total; i++ {
			addRow(content[i])
		}
		base := "Esc 返回"
		if total > visible {
			base = fmt.Sprintf("↑↓ 滚动  %d-%d / 共 %d  ·  Esc 返回", start+1, start+visible, total)
		}
		addRow(sweet.Line{{Text: fitText(base, usable), Style: "2"}})
		out = append(out, border("╰", "╯"))
		return out
	}

	maxEntries := (maxH - 5) / 2
	if maxEntries < 1 {
		t.closeSubagentPanel()
		return nil
	}
	visible := len(views)
	if visible > maxEntries {
		visible = maxEntries
	}
	t.subagentVisible = visible
	t.clampSubagentSelection(len(views))
	start := t.subagentScroll
	right := fmt.Sprintf("%d 个", len(views))
	if len(views) > visible {
		right = fmt.Sprintf("%d-%d / %d", start+1, start+visible, len(views))
	}
	addHeader("子代理", right)
	out = append(out, border("├", "┤"))
	for i := start; i < start+visible && i < len(views); i++ {
		for _, line := range t.subagentListRow(views[i], i == t.subagentSelected, usable) {
			t.subagentHitRel[len(out)] = i
			addRow(line)
		}
	}
	addRow(sweet.Line{{Text: fitText("↑↓ 选择  Enter 详情  Esc 关闭", usable), Style: "2"}})
	out = append(out, border("╰", "╯"))
	return out
}
