package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

func newSubagentPanelFixture(t *testing.T) *tui {
	t.Helper()
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	now := base
	ui := &tui{
		width: 100, height: 30, model: "DeepSeek V4.1 Flash",
		busy: true, thinkStarted: base,
		now: func() time.Time { return now }, toolStarts: map[string]time.Time{},
	}
	ui.onEvent(sweet.Record{
		Type: "tool_execution_start", ToolCallID: "call-1", ToolName: "subagent",
		Args: json.RawMessage(`{"agent":"sweet-worker","task":"分析并发死锁的根因并给出修复方案"}`),
	})
	progress := `{"details":{"mode":"single","runId":"r1","progress":[{"index":0,"agent":"sweet-worker","status":"running","task":"分析并发死锁的根因并给出修复方案","toolCount":3,"tokens":2400,"model":"magpie/openkodo/deepseek-v4.1-flash-1214:max","thinking":"max","durationMs":5200,"recentTools":["read","grep"],"recentOutput":["正在检查互斥锁顺序"]}]}}`
	now = base.Add(5200 * time.Millisecond)
	ui.onEvent(sweet.Record{Type: "tool_execution_update", ToolCallID: "call-1", ToolName: "subagent", PartialResult: json.RawMessage(progress)})

	ui.onEvent(sweet.Record{
		Type: "tool_execution_start", ToolCallID: "call-2", ToolName: "subagent",
		Args: json.RawMessage(`{"agent":"sweet-oracle","task":"核对测试失败原因并给出修复建议"}`),
	})
	end := `{"details":{"mode":"single","runId":"r2","results":[{"index":0,"agent":"sweet-oracle","exitCode":0,"task":"核对测试失败原因并给出修复建议","toolCount":5,"thinking":"high","model":"magpie/openkodo/deepseek-v4.1-flash-1214:high","durationMs":12300,"usage":{"input":500,"output":900,"cacheRead":1000,"cacheWrite":0,"cost":0.001,"turns":2},"recentTools":["read","grep"],"finalOutput":"已定位失败原因并补上回归测试。"}]}}`
	now = base.Add(12300 * time.Millisecond)
	ui.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "call-2", ToolName: "subagent", DurationMs: 12300, Result: json.RawMessage(end)})
	return ui
}

func TestSubagentStatusClickOpensListThenDetail(t *testing.T) {
	ui := newSubagentPanelFixture(t)
	rows := boxRows(ui.frame())
	h := ui.height
	top := rows[h-2]
	if !strings.Contains(top, "子代理 sweet-worker") || ui.subagentStatusHit.row != h-2 {
		t.Fatalf("top border = %q, status hit = %+v", top, ui.subagentStatusHit)
	}
	hit := ui.subagentStatusHit
	if got := cellsAt(top, hit.x1, hit.x2); !strings.Contains(got, "子代理 sweet-worker") || strings.Contains(got, "sweet-oracle") {
		t.Fatalf("status hit cells = %q, want only the running subagent status", got)
	}
	checklistClick(ui, hit.x1, hit.row)
	if !ui.subagentOpen || ui.subagentDetail {
		t.Fatalf("after status click open=%v detail=%v, want list", ui.subagentOpen, ui.subagentDetail)
	}

	rows = boxRows(ui.frame())
	list := allRows(rows, h)
	for _, want := range []string{"子代理", "2 个", "sweet-worker", "运行中", "3 个工具", "2.4K 词元", "5.2秒", "分析并发死锁", "sweet-oracle", "已完成", "5 个工具", "12.3秒", "核对测试失败原因", "Enter 详情", "Esc 关闭"} {
		if !strings.Contains(list, want) {
			t.Errorf("subagent list missing %q:\n%s", want, list)
		}
	}
	row := 0
	for y, idx := range ui.subagentHits {
		if idx == 1 {
			row = y
			break
		}
	}
	if row == 0 {
		t.Fatalf("second subagent row missing from hits: %+v", ui.subagentHits)
	}
	checklistClick(ui, 12, row)
	if !ui.subagentOpen || !ui.subagentDetail || ui.subagentSelected != 1 {
		t.Fatalf("after row click open=%v detail=%v selected=%d", ui.subagentOpen, ui.subagentDetail, ui.subagentSelected)
	}

	rows = boxRows(ui.frame())
	detail := allRows(rows, h)
	for _, want := range []string{
		"子代理 / sweet-oracle", "2/2", "状态", "已完成", "任务", "核对测试失败原因并给出修复建议",
		"模型", "magpie/openkodo/deepseek-v4.1-flash-1214:high", "思考强度", "高",
		"指标", "工具 5 个", "2.4K 词元", "耗时 12.3秒", "用量", "输入 500", "输出 900", "缓存 1,000", "2 轮",
		"最近工具", "read · grep", "已定位失败原因并补上回归测试。", "Esc 返回",
	} {
		if !strings.Contains(detail, want) {
			t.Errorf("subagent detail missing %q:\n%s", want, detail)
		}
	}

	ui.onKey(keyEvent{kind: keyEsc})
	if !ui.subagentOpen || ui.subagentDetail {
		t.Fatalf("Esc in detail should return to list: open=%v detail=%v", ui.subagentOpen, ui.subagentDetail)
	}
	ui.onKey(keyEvent{kind: keyEsc})
	if ui.subagentOpen {
		t.Fatal("second Esc should close the subagent panel")
	}
}

// A restored transcript settles each subagent call from its saved result:
// a finished child reads as completed and a timed-out one as failed, instead
// of both staying "running" from the call's start.
func TestRestoredSubagentHistorySettlesStatus(t *testing.T) {
	ui := &tui{width: 100, height: 30, model: "m", toolStarts: map[string]time.Time{}}
	ui.restoreHistory([]json.RawMessage{
		json.RawMessage(`{"role":"assistant","content":[{"type":"toolCall","id":"call-done","name":"subagent","arguments":{"agent":"sweet-quick","task":"read-only check"}},{"type":"toolCall","id":"call-timeout","name":"subagent","arguments":{"agent":"sweet-worker","task":"device check"}}]}`),
		json.RawMessage(`{"role":"toolResult","toolCallId":"call-done","toolName":"subagent","isError":false,"details":{"mode":"single","results":[{"index":0,"agent":"sweet-quick","task":"read-only check","exitCode":0}]}}`),
		json.RawMessage(`{"role":"toolResult","toolCallId":"call-timeout","toolName":"subagent","isError":true,"details":{}}`),
	})
	views := ui.subagentViews()
	if len(views) != 2 {
		t.Fatalf("subagent views = %d, want 2: %+v", len(views), views)
	}
	if views[0].status != "completed" {
		t.Fatalf("restored finished child status = %q, want completed", views[0].status)
	}
	if views[1].status != "failed" {
		t.Fatalf("restored timed-out child status = %q, want failed", views[1].status)
	}
}

func TestSubagentDetailShowsLiveProgressAndError(t *testing.T) {
	ui := newSubagentPanelFixture(t)
	ui.subagentOpen = true
	ui.subagentSelected = 0
	ui.subagentDetail = true
	ui.frame()

	rows := boxRows(ui.frame())
	detail := allRows(rows, ui.height)
	for _, want := range []string{"子代理 / sweet-worker", "运行中", "最近输出", "正在检查互斥锁顺序", "最高", "5.2秒"} {
		if !strings.Contains(detail, want) {
			t.Errorf("live detail missing %q:\n%s", want, detail)
		}
	}

	update := `{"details":{"mode":"single","runId":"r1","progress":[{"index":0,"agent":"sweet-worker","status":"failed","task":"分析并发死锁的根因并给出修复方案","toolCount":4,"tokens":3200,"model":"magpie/openkodo/deepseek-v4.1-flash-1214:max","thinking":"max","durationMs":9000,"recentTools":["read","grep","bash"],"error":"读取工作区失败"}]}}`
	ui.onEvent(sweet.Record{Type: "tool_execution_update", ToolCallID: "call-1", ToolName: "subagent", PartialResult: json.RawMessage(update)})
	rows = boxRows(ui.frame())
	detail = allRows(rows, ui.height)
	for _, want := range []string{"失败", "工具 4 个", "3.2K 词元", "9.0秒", "错误", "读取工作区失败", "read · grep · bash"} {
		if !strings.Contains(detail, want) {
			t.Errorf("updated detail missing %q:\n%s", want, detail)
		}
	}
}

func TestSubagentListScrollsAndFitsWidths(t *testing.T) {
	var children []subagentChild
	for i := 1; i <= 8; i++ {
		children = append(children, subagentChild{
			Agent: fmt.Sprintf("worker-%02d", i), Status: "completed",
			Task: fmt.Sprintf("任务说明 %02d", i), ToolCount: i, DurationMs: int64(i) * 1000,
		})
	}
	ui := &tui{
		width: 80, height: 18, model: "m", subagentOpen: true,
		items: []item{{kind: itemToolGroup, tools: []toolCall{{name: "subagent", subagents: children}}}},
	}
	rows := boxRows(ui.frame())
	text := allRows(rows, ui.height)
	if !strings.Contains(text, "1-4 / 8") || !strings.Contains(text, "worker-01") || strings.Contains(text, "worker-05") {
		t.Fatalf("first list window wrong:\n%s", text)
	}
	ui.onKey(keyEvent{kind: keyPgDn})
	rows = boxRows(ui.frame())
	text = allRows(rows, ui.height)
	if !strings.Contains(text, "2-5 / 8") || strings.Contains(text, "worker-01") || !strings.Contains(text, "worker-05") {
		t.Fatalf("first paged list wrong:\n%s", text)
	}
	ui.onKey(keyEvent{kind: keyPgDn})
	rows = boxRows(ui.frame())
	text = allRows(rows, ui.height)
	if !strings.Contains(text, "5-8 / 8") || !strings.Contains(text, "worker-08") || strings.Contains(text, "worker-04") {
		t.Fatalf("second paged list wrong:\n%s", text)
	}
	ui.onKey(keyEvent{kind: keyHome})
	rows = boxRows(ui.frame())
	if text := allRows(rows, ui.height); !strings.Contains(text, "worker-01") {
		t.Fatalf("Home did not return to the first subagent:\n%s", text)
	}

	for _, width := range []int{40, 60, 80, 100} {
		ui.width = width
		ui.height = 20
		rows := boxRows(ui.frame())
		for row, line := range rows {
			if got := sweet.DisplayWidth(line); got > width {
				t.Fatalf("width %d row %d is %d cells: %q", width, row, got, line)
			}
		}
	}
}

func TestSubagentStatusWithoutNameIsStillClickable(t *testing.T) {
	ui := &tui{
		width: 80, height: 20, model: "m", busy: true, thinkStarted: time.Unix(1000, 0),
		now:   func() time.Time { return time.Unix(1000, 5) },
		items: []item{{kind: itemToolGroup, tools: []toolCall{{name: "subagent", running: true, ops: []toolOp{{name: "subagent"}}}}}},
	}
	rows := boxRows(ui.frame())
	top := rows[ui.height-2]
	if !strings.Contains(top, "子代理") {
		t.Fatalf("top border missing generic subagent status: %q", top)
	}
	if ui.subagentStatusHit.row != ui.height-2 || ui.subagentStatusHit.x2 <= ui.subagentStatusHit.x1 {
		t.Fatalf("generic subagent status hit = %+v", ui.subagentStatusHit)
	}
}
