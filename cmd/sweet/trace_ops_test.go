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

// A codemode script prints whatever the commands it ran produced, so its error
// body usually contains "exit code 1" or "--- FAIL" even when the script itself
// never compiled. The tool that failed has to decide the bucket, not text that
// happens to appear in its output.
func TestClassifyFailureDecidesCodemodeByTool(t *testing.T) {
	cases := []struct {
		name string
		kind string
		msg  string
		want string
	}{
		{
			name: "script output with exit code 1 stays script_error",
			kind: "tool:codemode",
			msg:  "Script failed in 1.17s\n=== settingSelect ===\n./settings.go:1165:func settingSelect(...)\nScript error: sed: 1: \"func settingSelect\": invalid command code f\n[exit code 1]",
			want: "script_error",
		},
		{
			name: "script output with a failing test stays script_error",
			kind: "tool:codemode",
			msg:  "Script failed in 2.0s\n--- FAIL: TestThing (0.01s)\nScript error: exit status 1",
			want: "script_error",
		},
		{
			name: "build failure is still script_build_error",
			kind: "tool:codemode",
			msg:  "Script failed to build in 0.10s\n\n# codemode\nscript line 1:18: syntax error: unexpected name x in argument list",
			want: "script_build_error",
		},
		{
			name: "package clause misdetection is a build error",
			kind: "tool:codemode",
			msg:  "Script failed to build in 0.09s\n\nmain.go:1:1: expected 'package', found xxx",
			want: "script_build_error",
		},
		{
			name: "a real bash verification failure is untouched",
			kind: "tool:bash",
			msg:  "go test ./...\n--- FAIL: TestThing\n[exit code 1]",
			want: "verification_failed",
		},
		{
			name: "a real bash environment failure is untouched",
			kind: "tool:bash",
			msg:  "ls: /tmp/nope: No such file or directory",
			want: "environment",
		},
		{
			name: "timeout still wins for codemode",
			kind: "tool:codemode",
			msg:  "Script error: script timed out after 330000ms",
			want: "timeout",
		},
		{
			name: "abort still wins for codemode",
			kind: "tool:codemode",
			msg:  "Script aborted: The operation was aborted.",
			want: "user_aborted",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyFailure(tc.kind, tc.msg); got != tc.want {
				t.Fatalf("classifyFailure(%q) = %q, want %q", tc.kind, got, tc.want)
			}
		})
	}
}
