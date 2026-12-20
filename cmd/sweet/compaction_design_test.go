package main

import (
	"strings"
	"testing"
	"time"
)

func TestCompactionStatusUsesQuietChineseHierarchy(t *testing.T) {
	now := time.Unix(1000, 0)
	ui := &tui{
		width: 100, height: 20, model: "DeepSeek V4.1 Flash 1214",
		compacting: true, compactionStarted: now,
		now:    func() time.Time { return now.Add(25 * time.Second) },
		queued: []queuedPrompt{{text: "继续", shown: "继续"}},
	}
	lines := ui.queuedPromptLines(80)
	if len(lines) != 2 {
		t.Fatalf("queued lines = %d, want header + preview", len(lines))
	}
	header := lines[0]
	headerText := lineText(header)
	for _, want := range []string{"○ 待发 1 条 · 压缩完成后发送", "Esc 撤回"} {
		if !strings.Contains(headerText, want) {
			t.Errorf("queued header %q missing %q", headerText, want)
		}
	}
	if strings.Contains(headerText, "⏳") {
		t.Errorf("queued header still uses the loud hourglass: %q", headerText)
	}
	if got := spansWidth(header); got != 80 {
		t.Errorf("queued header width = %d, want right-aligned to 80: %q", got, headerText)
	}
	if len(header) < 4 || header[0].Style != "36" || header[1].Style != "36" || header[2].Style != "2" || header[len(header)-1].Style != "2" {
		t.Errorf("queued header hierarchy = %+v, want accent state, dim detail/hint", header)
	}
	if got := lineText(lines[1]); got != "  ↳ 继续" {
		t.Errorf("queued preview = %q, want subtle arrow", got)
	}

	progress := ui.bottomStatusSpans()
	if len(progress) != 3 {
		t.Fatalf("compaction progress spans = %+v, want label + separator + elapsed", progress)
	}
	if progress[0].Text != "✻ 正在压缩" || progress[0].Style != "36" ||
		progress[1].Text != " · " || progress[1].Style != "2" ||
		progress[2].Text != "25s" || progress[2].Style != "2" {
		t.Errorf("compaction progress spans = %+v", progress)
	}

	ui.compacting = false
	ui.compactionErr = "boom"
	if got := lineText(ui.bottomStatusSpans()); got != "压缩失败" {
		t.Errorf("failed compaction status = %q, want 压缩失败", got)
	} else if ui.bottomStatusSpans()[0].Style != "31" {
		t.Errorf("failed compaction style = %q, want red", ui.bottomStatusSpans()[0].Style)
	}
	ui.compactionAborted = true
	if got := lineText(ui.bottomStatusSpans()); got != "压缩已取消" {
		t.Errorf("cancelled compaction status = %q, want 压缩已取消", got)
	} else if ui.bottomStatusSpans()[0].Style != "33" {
		t.Errorf("cancelled compaction style = %q, want amber", ui.bottomStatusSpans()[0].Style)
	}
}
