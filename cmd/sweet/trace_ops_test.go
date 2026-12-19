package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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
