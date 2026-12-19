package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/justdoswift/sweet/sweet"
)

// checklistItem is one line of the task checklist maintained by the model's
// checklist tool. The TUI keeps the last successful list so the badge and
// popup stay in sync with what the model reported.
type checklistItem struct {
	Text   string `json:"text"`
	Status string `json:"status"`
}

func (it checklistItem) completed() bool { return it.Status == "completed" }

func checklistCounts(items []checklistItem) (done, total int) {
	for _, it := range items {
		if it.completed() {
			done++
		}
	}
	return done, len(items)
}

// parseChecklistPayload accepts all three shapes the checklist reaches the
// TUI in: tool arguments {"todos":[...]}, a live tool result
// {"details":{"todos":[...]}}, and a restored session tool-result details
// {"todos":[...]}. ok is false when no checklist array is present, so a
// failed or unrelated result never clears the visible list.
func parseChecklistPayload(raw json.RawMessage) ([]checklistItem, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var payload struct {
		Todos   []checklistItem `json:"todos"`
		Details json.RawMessage `json:"details"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil, false
	}
	if payload.Todos != nil {
		return normalizeChecklist(payload.Todos), true
	}
	if len(payload.Details) > 0 {
		return parseChecklistPayload(payload.Details)
	}
	return nil, false
}

func normalizeChecklist(items []checklistItem) []checklistItem {
	out := make([]checklistItem, 0, len(items))
	for _, it := range items {
		text := strings.TrimSpace(it.Text)
		if text == "" {
			continue
		}
		status := it.Status
		if status != "in_progress" && status != "completed" {
			status = "pending"
		}
		out = append(out, checklistItem{Text: text, Status: status})
	}
	return out
}

// applyChecklist replaces the visible list with the model's latest snapshot.
// An empty list clears the badge and closes an open popup.
func (t *tui) applyChecklist(items []checklistItem) {
	t.checklist = items
	if len(t.checklist) == 0 {
		t.checklistOpen = false
		t.checklistScroll = 0
		t.checklistVisible = 0
		return
	}
	t.clampChecklistScroll()
}

// completeChecklist closes out a normally finished turn. The model is asked
// to update the checklist itself, but if it writes the final answer without
// that last call, leaving stale pending items on the badge is misleading. A
// normal stop with no tool call means the turn is over; interrupted, errored,
// or continuing turns keep the unfinished list for the next prompt.
func (t *tui) completeChecklist() {
	if len(t.checklist) == 0 {
		return
	}
	items := make([]checklistItem, len(t.checklist))
	copy(items, t.checklist)
	changed := false
	for i := range items {
		if !items[i].completed() {
			items[i].Status = "completed"
			changed = true
		}
	}
	if changed {
		t.applyChecklist(items)
	}
}

func (t *tui) checklistMaxScroll() int {
	if t.checklistVisible <= 0 || len(t.checklist) <= t.checklistVisible {
		return 0
	}
	return len(t.checklist) - t.checklistVisible
}

func (t *tui) clampChecklistScroll() {
	if max := t.checklistMaxScroll(); t.checklistScroll > max {
		t.checklistScroll = max
	}
	if t.checklistScroll < 0 {
		t.checklistScroll = 0
	}
}

func (t *tui) toggleChecklist() {
	if len(t.checklist) == 0 {
		return
	}
	if t.checklistOpen {
		t.checklistOpen = false
		return
	}
	t.checklistOpen = true
	t.checklistScroll = 0
	t.statsOpen = false
	t.picker.open = false
}

func (t *tui) onChecklistKey(k keyEvent) {
	step := t.checklistVisible
	if step < 1 {
		step = 1
	}
	switch k.kind {
	case keyEsc, keyEnter, keyCtrlC:
		t.checklistOpen = false
	case keyUp:
		t.checklistScroll--
	case keyDown:
		t.checklistScroll++
	case keyPgUp:
		t.checklistScroll -= step
	case keyPgDn:
		t.checklistScroll += step
	default:
		return
	}
	t.clampChecklistScroll()
}

// checklistBadge returns the progress text and its style for the composer's
// top border. ok is false when there is no checklist to show.
func (t *tui) checklistBadge() (label, style string, ok bool) {
	done, total := checklistCounts(t.checklist)
	if total == 0 {
		return "", "", false
	}
	style = "1;36"
	if done == total {
		style = "1;32"
	}
	return fmt.Sprintf("%d/%d", done, total), style, true
}

// checklistLines renders the popup above the composer in the same framed
// panel style as the model picker. maxH is the room above the composer; when
// the list is taller than the panel, the remaining items scroll.
func (t *tui) checklistLines(w, maxH int) []sweet.Line {
	if !t.checklistOpen || len(t.checklist) == 0 {
		return nil
	}
	inner := w - 2
	if inner < 16 || maxH < 5 {
		return nil
	}
	usable := inner - 2
	border := func(left, right string) sweet.Line {
		return sweet.Line{{Text: left + strings.Repeat("─", inner) + right, Style: "2"}}
	}
	var out []sweet.Line
	out = append(out, border("╭", "╮"))
	addRow := func(spans []sweet.Span) {
		line := sweet.Line{{Text: "│", Style: "2"}, {Text: " "}}
		line = append(line, spans...)
		if pad := usable - spansWidth(spans); pad > 0 {
			line = append(line, sweet.Span{Text: strings.Repeat(" ", pad)})
		}
		line = append(line, sweet.Span{Text: " "}, sweet.Span{Text: "│", Style: "2"})
		out = append(out, line)
	}

	done, total := checklistCounts(t.checklist)
	countStyle := "1;36"
	if done == total {
		countStyle = "1;32"
	}
	count := fmt.Sprintf("%d/%d", done, total)
	pad := usable - sweet.DisplayWidth("Checklist") - sweet.DisplayWidth(count)
	if pad < 1 {
		pad = 1
	}
	addRow([]sweet.Span{
		{Text: "Checklist", Style: "1"},
		{Text: strings.Repeat(" ", pad)},
		{Text: count, Style: countStyle},
	})

	maxItems := maxH - 4
	if maxItems < 1 {
		maxItems = 1
	}
	visible := len(t.checklist)
	if visible > maxItems {
		visible = maxItems
	}
	t.checklistVisible = visible
	if maxScroll := len(t.checklist) - visible; t.checklistScroll > maxScroll {
		t.checklistScroll = maxScroll
	}
	if t.checklistScroll < 0 {
		t.checklistScroll = 0
	}
	start := t.checklistScroll
	for i := start; i < len(t.checklist) && i < start+maxItems; i++ {
		it := t.checklist[i]
		marker, markerStyle, textStyle := "○", "2", ""
		switch it.Status {
		case "completed":
			marker, markerStyle, textStyle = "✓", "32", "2"
		case "in_progress":
			marker, markerStyle, textStyle = "▸", "1;36", "1"
		}
		addRow([]sweet.Span{
			{Text: marker, Style: markerStyle},
			{Text: " "},
			{Text: fitText(it.Text, max(usable-2, 1)), Style: textStyle},
		})
	}

	hint := "Esc to close"
	if len(t.checklist) > visible {
		hint = fmt.Sprintf("↑↓ scroll  %d-%d of %d  Esc to close", start+1, start+visible, len(t.checklist))
	}
	addRow([]sweet.Span{{Text: fitText(hint, usable), Style: "2"}})
	out = append(out, border("╰", "╯"))
	return out
}
