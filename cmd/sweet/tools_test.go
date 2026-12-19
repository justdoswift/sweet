package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

// TestSubagentProgressUpdatesDigest: a running subagent shows its role, live
// thinking tier, tool count, tokens and elapsed time in the collapsed tool
// group, and the input box names the subagent that is taking the time.
func TestSubagentProgressUpdatesDigest(t *testing.T) {
	base := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	now := base
	tui := &tui{width: 100, streamIdx: -1, thinkIdx: -1, busy: true, thinkStarted: base, now: func() time.Time { return now }, toolStarts: map[string]time.Time{}}
	tui.onEvent(sweet.Record{
		Type:       "tool_execution_start",
		ToolCallID: "call-1",
		ToolName:   "subagent",
		Args:       json.RawMessage(`{"agent":"sweet-oracle","task":"分析并发死锁的根因并给出修复方案","async":false}`),
	})
	if len(tui.items) != 1 || tui.items[0].kind != itemToolGroup || len(tui.items[0].tools) != 1 {
		t.Fatalf("items after subagent start = %+v", tui.items)
	}
	update := `{"details":{"mode":"single","runId":"r1","results":[],"progress":[{"index":0,"agent":"sweet-oracle","status":"running","task":"分析并发死锁的根因并给出修复方案","toolCount":3,"tokens":2400,"model":"magpie/openkodo/deepseek-v4.1-flash-1214:max","thinking":"max","durationMs":5200,"recentTools":["read","grep"]}]}}`
	now = base.Add(5200 * time.Millisecond)
	tui.onEvent(sweet.Record{Type: "tool_execution_update", ToolCallID: "call-1", ToolName: "subagent", PartialResult: json.RawMessage(update)})

	lines := tui.items[0].render(100, false)
	if len(lines) != 2 {
		t.Fatalf("collapsed subagent group = %d lines, want 2: %+v", len(lines), lines)
	}
	if got := lineText(lines[0]); !strings.HasPrefix(got, "● Delegated 1 subagent") {
		t.Errorf("summary = %q", got)
	}
	digest := lineText(lines[1])
	for _, want := range []string{"sweet-oracle", "(max)", "running", "3 tools", "2.4K tok", "5.2s"} {
		if !strings.Contains(digest, want) {
			t.Errorf("digest %q missing %q", digest, want)
		}
	}
	if got := tui.status(); !strings.HasPrefix(got, "Subagent sweet-oracle") {
		t.Errorf("status = %q, want the running subagent", got)
	}

	end := `{"details":{"mode":"single","runId":"r1","results":[{"index":0,"agent":"sweet-oracle","exitCode":0,"usage":{"input":500,"output":900,"cacheRead":1000,"cacheWrite":0,"cost":0.001,"turns":2},"model":"magpie/openkodo/deepseek-v4.1-flash-1214:max","thinking":"max","finalOutput":"根因是共享 map 没有加锁。\n建议加 sync.Mutex。"}]}}`
	now = base.Add(9000 * time.Millisecond)
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "call-1", ToolName: "subagent", DurationMs: 9000, Result: json.RawMessage(end)})

	expanded := tui.items[0].render(100, true)
	var joined []string
	for _, l := range expanded {
		joined = append(joined, lineText(l))
	}
	all := strings.Join(joined, "\n")
	for _, want := range []string{"sweet-oracle", "(max)", "2.4K tok", "5.2s", "→ 根因是共享 map 没有加锁。"} {
		if !strings.Contains(all, want) {
			t.Errorf("expanded subagent view missing %q:\n%s", want, all)
		}
	}
	if got := tui.status(); !strings.Contains(got, "Thinking") {
		t.Errorf("status after subagent ended = %q", got)
	}
}

// TestParallelSubagentDigest: one parallel workflow call reports its children
// and how many are running versus done.
func TestParallelSubagentDigest(t *testing.T) {
	tui := &tui{width: 100, streamIdx: -1, thinkIdx: -1, busy: true, toolStarts: map[string]time.Time{}}
	tui.onEvent(sweet.Record{
		Type:       "tool_execution_start",
		ToolCallID: "call-p",
		ToolName:   "subagent",
		Args:       json.RawMessage(`{"workflow":"parallel","args":{"tasks":[{"agent":"sweet-quick","task":"查看 src/a.go"},{"agent":"sweet-quick","task":"查看 src/b.go"}]},"async":false}`),
	})
	update := `{"details":{"mode":"workflow","runId":"r2","workflowChildren":{"children":[{"childId":"task-1","state":"running","agent":"sweet-quick","model":"magpie/openkodo/deepseek-v4.1-flash-1214:off"},{"childId":"task-2","state":"completed","agent":"sweet-quick","model":"magpie/openkodo/deepseek-v4.1-flash-1214:off"}]}}}`
	tui.onEvent(sweet.Record{Type: "tool_execution_update", ToolCallID: "call-p", ToolName: "subagent", PartialResult: json.RawMessage(update)})
	lines := tui.items[0].render(100, false)
	if got := lineText(lines[0]); !strings.HasPrefix(got, "● Delegated 2 subagents") {
		t.Errorf("summary = %q", got)
	}
	digest := lineText(lines[1])
	for _, want := range []string{"sweet-quick × 2", "1 running", "1 done"} {
		if !strings.Contains(digest, want) {
			t.Errorf("digest %q missing %q", digest, want)
		}
	}
	if got := tui.status(); !strings.HasPrefix(got, "Subagent sweet-quick") {
		t.Errorf("status = %q", got)
	}
}

// TestNestedToolCallsStayInParentGroup: a codemode script's bash call is not
// a second top-level tool; it is recorded as what codemode ran.
func TestNestedToolCallsStayInParentGroup(t *testing.T) {
	tui := &tui{width: 100, streamIdx: -1, thinkIdx: -1, busy: true, toolStarts: map[string]time.Time{}}
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolCallID: "c1", ToolName: "codemode", Args: json.RawMessage(`{"code":"const r = await tools.bash({command: 'go test ./...'})\nconsole.log(r.output)"}`)})
	tui.onEvent(sweet.Record{Type: "tool_execution_start", ToolCallID: "c1/1", ParentToolCallID: "c1", ToolName: "bash", Args: json.RawMessage(`{"command":"go test ./..."}`)})
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "c1/1", ParentToolCallID: "c1", ToolName: "bash"})
	tui.onEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "c1", ToolName: "codemode"})
	if len(tui.items) != 1 || len(tui.items[0].tools) != 1 {
		t.Fatalf("nested call became its own tool: %+v", tui.items)
	}
	lines := tui.items[0].render(100, false)
	if len(lines) != 1 {
		t.Fatalf("collapsed codemode group = %d lines, want 1: %+v", len(lines), lines)
	}
	if got := lineText(lines[0]); got != "✓ Ran 1 command ▸" {
		t.Errorf("summary = %q", got)
	}
}

// TestToolDigestFitsWidth: an Amp-style summary never exceeds the terminal
// width, even with many categories or CJK text.
func TestToolDigestFitsWidth(t *testing.T) {
	it := &item{kind: itemToolGroup, tools: []toolCall{
		{name: "bash", args: "go test ./...", ops: []toolOp{{name: "bash"}}},
		{name: "read", args: "internal/some/very/long/path/file.go", ops: []toolOp{{name: "read", path: "internal/some/very/long/path/file.go"}}},
		{name: "read", args: "shot.png", ops: []toolOp{{name: "read", path: "shot.png"}}},
		{name: "edit", args: "a.go", ops: []toolOp{{name: "edit", path: "a.go", added: 12, removed: 3, diff: true}}},
		{name: "grep", args: "foo", ops: []toolOp{{name: "grep"}}},
		{name: "subagent", subagents: []subagentChild{{Agent: "sweet-quick", Thinking: "off", Task: "只读查看多个模块并总结所有函数签名和调用关系"}}, ops: []toolOp{{name: "subagent"}}},
	}}
	for _, width := range []int{40, 60, 80, 120} {
		lines := it.render(width, false)
		if len(lines) != 1 {
			t.Fatalf("width %d: %d lines, want 1", width, len(lines))
		}
		if got := lines[0].Width(); got > width {
			t.Errorf("width %d: summary is %d cells: %q", width, got, lineText(lines[0]))
		}
	}
}

// TestSessionTraceRecordsRawEventsAndNotes: the trace file keeps every field
// of every event verbatim plus Sweet's own notes, and can be turned off.
func TestSessionTraceRecordsRawEventsAndNotes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_LOG_DIR", dir)
	t.Setenv("SWEET_LOG", "")
	tr := newSessionTrace("test")
	if tr == nil {
		t.Fatal("trace was not created")
	}
	raw := `{"type":"tool_execution_end","toolName":"bash","result":{"x":1},"customField":"kept"}`
	tr.event(sweet.Record{Type: "tool_execution_end", ToolName: "bash", Raw: json.RawMessage(raw)})
	tr.note("user_prompt", map[string]any{"text": "hello"})
	path := tr.Path()
	tr.close()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 4 {
		t.Fatalf("trace lines = %d: %s", len(lines), data)
	}
	if !strings.Contains(lines[0], `"type":"trace_start"`) {
		t.Errorf("first line = %s", lines[0])
	}
	foundRaw, foundNote, foundEnd := false, false, false
	for _, line := range lines {
		if strings.Contains(line, `"customField":"kept"`) && strings.Contains(line, `"type":"event"`) {
			foundRaw = true
		}
		if strings.Contains(line, `"type":"user_prompt"`) && strings.Contains(line, `"hello"`) {
			foundNote = true
		}
		if strings.Contains(line, `"type":"trace_end"`) {
			foundEnd = true
		}
	}
	if !foundRaw || !foundNote || !foundEnd {
		t.Fatalf("trace missing pieces: raw=%v note=%v end=%v\n%s", foundRaw, foundNote, foundEnd, data)
	}

	t.Setenv("SWEET_LOG", "0")
	if off := newSessionTrace("test"); off != nil {
		t.Fatal("SWEET_LOG=0 did not disable tracing")
	}
}

// TestSessionTraceToolTimingAndSetup: the trace derives per-tool timing and
// separates leaf install/download setup time from ordinary tool time.
func TestSessionTraceToolTimingAndSetup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_LOG_DIR", dir)
	t.Setenv("SWEET_LOG", "")
	tr := newSessionTrace("test")
	if tr == nil {
		t.Fatal("trace was not created")
	}
	tr.event(sweet.Record{Type: "tool_execution_start", ToolCallID: "c1", ToolName: "codemode", Args: json.RawMessage(`{"code":"..."}`)})
	tr.event(sweet.Record{Type: "tool_execution_start", ToolCallID: "c1/1", ParentToolCallID: "c1", ToolName: "bash", Args: json.RawMessage(`{"command":"python3 -m pip install foo"}`)})
	tr.event(sweet.Record{Type: "tool_execution_end", ToolCallID: "c1/1", ParentToolCallID: "c1", ToolName: "bash", DurationMs: 120})
	tr.event(sweet.Record{Type: "tool_execution_end", ToolCallID: "c1", ToolName: "codemode", DurationMs: 200})
	tr.event(sweet.Record{Type: "tool_execution_start", ToolCallID: "c2", ToolName: "bash", Args: json.RawMessage(`{"command":"echo hi"}`)})
	tr.event(sweet.Record{Type: "tool_execution_end", ToolCallID: "c2", ToolName: "bash", DurationMs: 50})
	path := tr.Path()
	tr.close()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var timings []map[string]any
	var end map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		switch rec["type"] {
		case "tool_timing":
			timings = append(timings, rec)
		case "trace_end":
			end = rec
		}
	}
	if len(timings) != 3 {
		t.Fatalf("tool_timing records = %d, want 3: %v", len(timings), timings)
	}
	if got := timings[0]; got["tool"] != "bash" || got["setup"] != true || got["duration_ms"] != float64(120) || got["parent_tool_call_id"] != "c1" {
		t.Errorf("nested setup timing = %v", got)
	}
	if got := timings[1]; got["tool"] != "codemode" || got["setup"] != false || got["duration_ms"] != float64(200) {
		t.Errorf("codemode timing = %v", got)
	}
	if got := timings[2]; got["tool"] != "bash" || got["setup"] != false || got["duration_ms"] != float64(50) {
		t.Errorf("ordinary bash timing = %v", got)
	}
	if end == nil {
		t.Fatal("missing trace_end")
	}
	for key, want := range map[string]float64{"tool_calls": 3, "tool_time_ms": 250, "setup_calls": 1, "setup_time_ms": 120} {
		if got := end[key]; got != want {
			t.Errorf("trace_end %s = %v, want %v", key, got, want)
		}
	}
}

func TestIsSetupCommand(t *testing.T) {
	cases := map[string]bool{
		"python3 -m pip install foo":       true,
		"npm ci":                           true,
		"apt-get update":                   true,
		"curl -o /tmp/x https://a":         true,
		"git clone https://a/b":            true,
		"cd /app && npm install":           true,
		"set -e; python3 -m pip install x": true,
		"echo npm install":                 false,
		"git commit -m 'npm install'":      false,
		"echo hi":                          false,
		"git status":                       false,
		"pytest -q":                        false,
	}
	for cmd, want := range cases {
		if got := isSetupCommand(cmd); got != want {
			t.Errorf("isSetupCommand(%q) = %v, want %v", cmd, got, want)
		}
	}
}

// TestWithFusionEnvReplacesInheritedValue: --fusion is the only source of
// truth for the child's SWEET_FUSION flag.
func TestWithFusionEnvReplacesInheritedValue(t *testing.T) {
	env := withFusionEnv([]string{"HOME=/x", "SWEET_FUSION=1", "TERM=x"}, false)
	for _, kv := range env {
		if strings.HasPrefix(kv, "SWEET_FUSION=") {
			t.Fatalf("inherited fusion flag survived --fusion=false: %v", env)
		}
	}
	env = withFusionEnv([]string{"HOME=/x", "SWEET_FUSION=1"}, true)
	n := 0
	for _, kv := range env {
		if kv == "SWEET_FUSION=1" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("SWEET_FUSION=1 appears %d times: %v", n, env)
	}
}

// TestWithPlanDEnvReplacesInheritedValue: --plan-d is the only source of
// truth for the child's SWEET_PLAN_D flag; disabling writes an explicit 0
// because Plan D is the default.
func TestWithPlanDEnvReplacesInheritedValue(t *testing.T) {
	env := withPlanDEnv([]string{"HOME=/x", "SWEET_PLAN_D=1", "TERM=x"}, false)
	n := 0
	for _, kv := range env {
		if kv == "SWEET_PLAN_D=0" {
			n++
		}
		if strings.HasPrefix(kv, "SWEET_PLAN_D=") && kv != "SWEET_PLAN_D=0" {
			t.Fatalf("unexpected plan-d flag survived --plan-d=false: %v", env)
		}
	}
	if n != 1 {
		t.Fatalf("SWEET_PLAN_D=0 appears %d times: %v", n, env)
	}
	env = withPlanDEnv([]string{"HOME=/x", "SWEET_PLAN_D=0"}, true)
	n = 0
	for _, kv := range env {
		if kv == "SWEET_PLAN_D=1" {
			n++
		}
		if strings.HasPrefix(kv, "SWEET_PLAN_D=") && kv != "SWEET_PLAN_D=1" {
			t.Fatalf("unexpected plan-d flag survived --plan-d=true: %v", env)
		}
	}
	if n != 1 {
		t.Fatalf("SWEET_PLAN_D=1 appears %d times: %v", n, env)
	}
}

func TestWithHarnessVersionEnvReplacesInheritedValue(t *testing.T) {
	cases := []struct{ version, planVariant, wantVersion, wantPlan string }{
		{"0.0.1", "", "0.0.1", "f"},
		{"0.0.2", "", "0.0.2", "f2"},
		{"0.0.1", "f2", "0.0.1", "f"},
		{"", "f", "0.0.1", "f"},
		{"", "f2", "0.0.2", "f2"},
		{"", "", "0.0.2", "f2"},
		{"f2", "", "0.0.2", "f2"},
		{"0.0.6-beta", "", "0.0.6-beta", "f6"},
		{"", "f6", "0.0.6-beta", "f6"},
		{"f6", "", "0.0.6-beta", "f6"},
	}
	for _, tc := range cases {
		env := withHarnessVersionEnv([]string{"HOME=/x", "SWEET_HARNESS_VERSION=0.0.1", "SWEET_PLAN_VARIANT=f", "TERM=x"}, tc.version, tc.planVariant)
		want := map[string]string{"HOME": "/x", "TERM": "x", "SWEET_HARNESS_VERSION": tc.wantVersion, "SWEET_PLAN_VARIANT": tc.wantPlan}
		got := map[string]string{}
		for _, kv := range env {
			k, v, ok := strings.Cut(kv, "=")
			if ok {
				got[k] = v
			}
		}
		if len(got) != len(want) {
			t.Fatalf("version=%q variant=%q env = %v, want %v", tc.version, tc.planVariant, env, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("version=%q variant=%q env %s = %q, want %q", tc.version, tc.planVariant, k, got[k], v)
			}
		}
	}
}

// TestFusionLabelShownInInputBox: Fusion mode is visible next to the model.
func TestFusionLabelShownInInputBox(t *testing.T) {
	tui := &tui{width: 100, height: 20, model: "DeepSeek V4.1 Flash", fusion: true}
	footer := strings.Join(frameSegments(tui.frame())[tui.height-2], "")
	if !strings.Contains(footer, "DeepSeek V4.1 Flash · Fusion") {
		t.Errorf("footer = %q, want Fusion label", footer)
	}
}

// TestTUIRecordsEventsInTrace: the TUI forwards every Pi event to its trace.
func TestTUIRecordsEventsInTrace(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_LOG_DIR", dir)
	t.Setenv("SWEET_LOG", "")
	tui := &tui{width: 80, streamIdx: -1, thinkIdx: -1, trace: newSessionTrace("tui-test"), toolStarts: map[string]time.Time{}}
	tui.onEvent(sweet.Record{Type: "agent_settled", Raw: json.RawMessage(`{"type":"agent_settled","aborted":false}`)})
	tui.trace.close()
	data, err := os.ReadFile(tui.trace.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"type":"agent_settled"`) {
		t.Fatalf("TUI trace did not record the event: %s", data)
	}
}

func TestPromptWaitTimeoutFollowsBudget(t *testing.T) {
	t.Setenv("SWEET_TIME_BUDGET_SEC", "")
	if got := promptWaitTimeout(); got != 2*time.Minute {
		t.Fatalf("default timeout = %v, want 2m", got)
	}
	t.Setenv("SWEET_TIME_BUDGET_SEC", "300")
	if got := promptWaitTimeout(); got != 315*time.Second {
		t.Fatalf("budget timeout = %v, want 315s", got)
	}
}
