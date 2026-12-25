package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/justdoswift/sweet/sweet"
)

func TestTraceFailureClassificationAndInterruptions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_LOG_DIR", dir)
	t.Setenv("SWEET_LOG", "1")
	tr := newSessionTrace("test")
	if tr == nil {
		t.Fatal("newSessionTrace returned nil")
	}
	tr.recordToolEvent(sweet.Record{Type: "tool_execution_start", ToolCallID: "c1", ToolName: "codemode"})
	tr.recordToolEvent(sweet.Record{Type: "tool_execution_start", ToolCallID: "b1", ParentToolCallID: "c1", ToolName: "bash"})
	tr.recordToolEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "b1", ParentToolCallID: "c1", ToolName: "bash", IsError: true,
		Result: json.RawMessage(`{"content":[{"text":"timed out after 25s: the command was stopped"}]}`)})
	tr.recordToolEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "c1", ToolName: "codemode", IsError: true,
		Result: json.RawMessage(`{"content":[{"text":"Script failed: timed out after 25s: the command was stopped"}]}`)})
	tr.recordOperation("tool", "codemode", 0, 10, false, map[string]any{
		"error": "Could not find the exact text in main.go", "root_tool": "edit",
	})
	tr.recordOperation("tool", "codemode", 0, 10, false, map[string]any{
		"error": "Script aborted: The operation was aborted.", "root_tool": "bash",
	})
	tr.recordOperation("request", "m", 0, 10, false, map[string]any{
		"error": "The operation was aborted.", "failure_kind": "user_aborted",
	})
	tr.recordOperation("task", "task", 0, 10, false, map[string]any{"error": "aborted", "failure_kind": "user_aborted"})
	tr.recordOperation("task", "task", 0, 10, false, map[string]any{"error": "trace closed before settle", "failure_kind": "unsettled"})
	tr.recordOperation("tool", "bash", 0, 10, false, map[string]any{"error": "--- FAIL: TestThing ... [exit code 1]"})
	tr.close()

	data, err := os.ReadFile(filepath.Join(dir, "summary.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := splitLines(data)
	var rec map[string]any
	if err := json.Unmarshal(lines[len(lines)-1], &rec); err != nil {
		t.Fatalf("summary line: %v", err)
	}
	if rec["task_failures"].(float64) != 0 || rec["interruptions"].(float64) != 4 {
		t.Fatalf("task summary failures=%v interruptions=%v, want 0 and 4", rec["task_failures"], rec["interruptions"])
	}
	ops := rec["operations"].(map[string]any)
	codemode := ops["tool/codemode"].(map[string]any)
	if codemode["failures"].(float64) != 2 || codemode["interruptions"].(float64) != 1 {
		t.Fatalf("codemode failures/interruptions = %v/%v, want 2/1", codemode["failures"], codemode["interruptions"])
	}
	kinds := codemode["failure_kinds"].(map[string]any)
	if kinds["timeout"].(float64) != 1 || kinds["validation"].(float64) != 1 || kinds["user_aborted"].(float64) != 1 {
		t.Fatalf("codemode failure kinds = %v", kinds)
	}
	roots := codemode["root_tools"].(map[string]any)
	if roots["bash"].(float64) != 2 || roots["edit"].(float64) != 1 {
		t.Fatalf("codemode root tools = %v, want bash 2 edit 1", roots)
	}
	req := ops["request/m"].(map[string]any)
	if req["failures"].(float64) != 0 || req["interruptions"].(float64) != 1 {
		t.Fatalf("request failures/interruptions = %v/%v, want 0/1", req["failures"], req["interruptions"])
	}
	bash := ops["tool/bash"].(map[string]any)
	if bash["failure_kinds"].(map[string]any)["verification_failed"].(float64) != 1 {
		t.Fatalf("bash failure kinds = %v, want verification_failed", bash["failure_kinds"])
	}
}

func splitLines(data []byte) [][]byte {
	var out [][]byte
	start := 0
	for i, b := range data {
		if b == '\n' {
			if i > start {
				out = append(out, data[start:i])
			}
			start = i + 1
		}
	}
	if start < len(data) {
		out = append(out, data[start:])
	}
	return out
}

func TestTraceFailureSamplesBoundedAndRedacted(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_LOG_DIR", dir)
	t.Setenv("SWEET_LOG", "1")
	tr := newSessionTrace("test")
	if tr == nil {
		t.Fatal("newSessionTrace returned nil")
	}
	for i := 0; i < 7; i++ {
		tr.recordOperation("tool", "codemode", 0, 10, false, map[string]any{
			"error":     "script failed password=secret" + string(rune('0'+i)) + " boom",
			"root_tool": "edit",
		})
	}
	tr.recordOperation("tool", "codemode", 0, 10, false, map[string]any{
		"error": "aborted", "failure_kind": "user_aborted",
	})
	tr.close()
	data, err := os.ReadFile(filepath.Join(dir, "summary.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := splitLines(data)
	var rec map[string]any
	if err := json.Unmarshal(lines[len(lines)-1], &rec); err != nil {
		t.Fatalf("summary line: %v", err)
	}
	ops := rec["operations"].(map[string]any)
	codemode := ops["tool/codemode"].(map[string]any)
	samples, ok := codemode["failure_samples"].([]any)
	if !ok || len(samples) != 5 {
		t.Fatalf("failure_samples = %v (type %T), want 5 entries", codemode["failure_samples"], codemode["failure_samples"])
	}
	first := samples[0].(map[string]any)
	if first["failure_kind"] != "script_error" || first["tool"] != "edit" || first["at"] == "" {
		t.Fatalf("first failure sample = %v", first)
	}
	errText, _ := first["error"].(string)
	if !strings.Contains(errText, "[REDACTED]") || strings.Contains(errText, "secret0") {
		t.Fatalf("failure sample was not redacted: %q", errText)
	}
	if codemode["failures"].(float64) != 7 || codemode["interruptions"].(float64) != 1 {
		t.Fatalf("codemode failures/interruptions = %v/%v, want 7/1", codemode["failures"], codemode["interruptions"])
	}
}

// TestTraceAutoRetryRecoveryAccounting checks that a failed request/turn
// attempt is moved from failures to recovered when Pi reports a successful
// auto retry, while a failed retry chain keeps the failure counted.
func TestTraceAutoRetryRecoveryAccounting(t *testing.T) {
	failMsg := json.RawMessage(`{"role":"assistant","model":"model","provider":"magpie","stopReason":"error","errorMessage":"OpenKodo: connection lost mid-reply (ECONNRESET)"}`)
	okMsg := json.RawMessage(`{"role":"assistant","model":"model","provider":"magpie","stopReason":"stop"}`)
	assistant := json.RawMessage(`{"role":"assistant"}`)

	t.Run("recovered", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("SWEET_LOG_DIR", dir)
		t.Setenv("SWEET_LOG", "1")
		tr := newSessionTrace("test")
		if tr == nil {
			t.Fatal("newSessionTrace returned nil")
		}
		tr.recordOperationEvent(sweet.Record{Type: "turn_start"})
		tr.recordOperationEvent(sweet.Record{Type: "message_start", Message: assistant})
		tr.recordOperationEvent(sweet.Record{Type: "message_end", Message: failMsg})
		tr.recordOperationEvent(sweet.Record{Type: "turn_end", Message: failMsg})
		tr.recordOperationEvent(sweet.Record{Type: "auto_retry_start"})
		tr.recordOperationEvent(sweet.Record{Type: "turn_start"})
		tr.recordOperationEvent(sweet.Record{Type: "message_start", Message: assistant})
		tr.recordOperationEvent(sweet.Record{Type: "message_end", Message: okMsg})
		tr.recordOperationEvent(sweet.Record{Type: "auto_retry_end", Success: true})
		tr.recordOperationEvent(sweet.Record{Type: "turn_end", Message: okMsg})
		tr.close()

		data, err := os.ReadFile(filepath.Join(dir, "summary.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		lines := splitLines(data)
		var rec map[string]any
		if err := json.Unmarshal(lines[len(lines)-1], &rec); err != nil {
			t.Fatalf("summary line: %v", err)
		}
		ops := rec["operations"].(map[string]any)
		for _, key := range []string{"request/model", "turn/turn"} {
			op := ops[key].(map[string]any)
			if op["count"].(float64) != 2 || op["failures"].(float64) != 0 || op["recovered"].(float64) != 1 {
				t.Fatalf("%s = %v, want count 2 failures 0 recovered 1", key, op)
			}
			for _, gone := range []string{"failure_kinds", "failure_samples", "last_error"} {
				if _, ok := op[gone]; ok {
					t.Fatalf("%s kept %s after successful retry: %v", key, gone, op)
				}
			}
		}
	})

	t.Run("retry_failed", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("SWEET_LOG_DIR", dir)
		t.Setenv("SWEET_LOG", "1")
		tr := newSessionTrace("test")
		if tr == nil {
			t.Fatal("newSessionTrace returned nil")
		}
		tr.recordOperationEvent(sweet.Record{Type: "turn_start"})
		tr.recordOperationEvent(sweet.Record{Type: "message_start", Message: assistant})
		tr.recordOperationEvent(sweet.Record{Type: "message_end", Message: failMsg})
		tr.recordOperationEvent(sweet.Record{Type: "turn_end", Message: failMsg})
		tr.recordOperationEvent(sweet.Record{Type: "auto_retry_start"})
		tr.recordOperationEvent(sweet.Record{Type: "auto_retry_end", Success: false})
		tr.close()

		data, err := os.ReadFile(filepath.Join(dir, "summary.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		lines := splitLines(data)
		var rec map[string]any
		if err := json.Unmarshal(lines[len(lines)-1], &rec); err != nil {
			t.Fatalf("summary line: %v", err)
		}
		ops := rec["operations"].(map[string]any)
		for _, key := range []string{"request/model", "turn/turn"} {
			op := ops[key].(map[string]any)
			if op["count"].(float64) != 1 || op["failures"].(float64) != 1 {
				t.Fatalf("%s = %v, want count 1 failures 1", key, op)
			}
			if _, ok := op["recovered"]; ok {
				t.Fatalf("%s recovered a failed retry: %v", key, op)
			}
			if op["failure_kinds"].(map[string]any)["provider_error"].(float64) != 1 {
				t.Fatalf("%s failure_kinds = %v, want provider_error 1", key, op["failure_kinds"])
			}
		}
	})
}

// TestTraceCountsPigNestedToolCallsOnce: PiG emits codemode's nested tools
// with call ids like "<parent>/1" and no parentToolCallId. They must be
// folded into the parent operation instead of being counted as top-level
// tools, otherwise codemode time and its bash/read/edit children are summed
// twice in summary.jsonl and the stats view.
func TestTraceCountsPigNestedToolCallsOnce(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_LOG_DIR", dir)
	t.Setenv("SWEET_LOG", "1")
	tr := newSessionTrace("test")
	if tr == nil {
		t.Fatal("newSessionTrace returned nil")
	}
	parent := "call_e8c876d7b9114941b490651b97b41b7b"
	tr.recordToolEvent(sweet.Record{Type: "tool_execution_start", ToolCallID: parent, ToolName: "codemode"})
	tr.recordToolEvent(sweet.Record{Type: "tool_execution_start", ToolCallID: parent + "/1", ToolName: "write"})
	tr.recordToolEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: parent + "/1", ToolName: "write", DurationMs: 12})
	tr.recordToolEvent(sweet.Record{Type: "tool_execution_start", ToolCallID: parent + "/2", ToolName: "bash"})
	tr.recordToolEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: parent + "/2", ToolName: "bash", DurationMs: 77, IsError: true})
	tr.recordToolEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: parent, ToolName: "codemode", DurationMs: 1121})
	// A top-level call whose id happens to contain a slash with a non-numeric
	// suffix must stay top-level.
	tr.recordToolEvent(sweet.Record{Type: "tool_execution_start", ToolCallID: "call_multi/bash", ToolName: "bash"})
	tr.recordToolEvent(sweet.Record{Type: "tool_execution_end", ToolCallID: "call_multi/bash", ToolName: "bash", DurationMs: 40})
	tr.close()

	data, err := os.ReadFile(filepath.Join(dir, "summary.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := splitLines(data)
	var rec map[string]any
	if err := json.Unmarshal(lines[len(lines)-1], &rec); err != nil {
		t.Fatalf("summary line: %v", err)
	}
	ops := rec["operations"].(map[string]any)
	codemode, ok := ops["tool/codemode"].(map[string]any)
	if !ok {
		t.Fatalf("missing tool/codemode in operations: %v", ops)
	}
	if codemode["count"].(float64) != 1 || codemode["total_ms"].(float64) != 1121 || codemode["failures"].(float64) != 0 {
		t.Fatalf("tool/codemode = %v, want count 1 total_ms 1121 failures 0", codemode)
	}
	for _, nested := range []string{"tool/write", "tool/read", "tool/edit"} {
		if _, exists := ops[nested]; exists {
			t.Fatalf("nested %s leaked into top-level operations: %v", nested, ops[nested])
		}
	}
	bash, ok := ops["tool/bash"].(map[string]any)
	if !ok {
		t.Fatalf("top-level bash missing: %v", ops)
	}
	if bash["count"].(float64) != 1 || bash["total_ms"].(float64) != 40 {
		t.Fatalf("tool/bash = %v, want only the top-level call (count 1, 40ms)", bash)
	}
	// The nested failing bash is attributed to its parent codemode call as a
	// root tool, not reported as a separate top-level failure.
	if _, hasFailures := codemode["root_tools"]; hasFailures {
		t.Fatalf("codemode recorded a root_tool for a successful parent: %v", codemode)
	}
}

func TestEffectiveParentToolCallID(t *testing.T) {
	cases := []struct {
		id, parent, want string
	}{
		{"call_a/1", "", "call_a"},
		{"call_a/12", "call_a", "call_a"},
		{"call_a/1/2", "", "call_a/1"},
		{"call_a", "", ""},
		{"call_a/abc", "", ""},
		{"call_a/", "", ""},
		{"/1", "", ""},
		{"", "", ""},
	}
	for _, c := range cases {
		r := sweet.Record{ToolCallID: c.id, ParentToolCallID: c.parent}
		if got := r.EffectiveParentToolCallID(); got != c.want {
			t.Errorf("EffectiveParentToolCallID(%q, parent %q) = %q, want %q", c.id, c.parent, got, c.want)
		}
	}
}
