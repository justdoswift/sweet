package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

// traceOpStat is one operation group's aggregate for a session.
type traceOpStat struct {
	Kind     string
	Name     string
	Count    int
	Failures int
	Setup    int
	TotalMs  int64
	MaxMs    int64
}

// traceTask is one user prompt → agent_settled task span.
type traceTask struct {
	StartMs    int64  `json:"start_ms"`
	DurationMs int64  `json:"duration_ms"`
	Success    bool   `json:"success"`
	Prompt     string `json:"prompt,omitempty"`
}

type traceMessage struct {
	Role         string `json:"role"`
	Model        string `json:"model"`
	Provider     string `json:"provider"`
	StopReason   string `json:"stopReason"`
	ErrorMessage string `json:"errorMessage"`
	Usage        *struct {
		Input      int `json:"input"`
		Output     int `json:"output"`
		CacheRead  int `json:"cacheRead"`
		CacheWrite int `json:"cacheWrite"`
		Total      int `json:"totalTokens"`
		Cost       struct {
			Total float64 `json:"total"`
		} `json:"cost"`
	} `json:"usage"`
}

func stopSucceeded(reason, errMsg string) bool {
	return errMsg == "" && reason != "error" && reason != "aborted"
}

func messageUsageExtra(msg traceMessage) map[string]any {
	extra := map[string]any{}
	if msg.Model != "" {
		extra["model"] = msg.Model
	}
	if msg.Provider != "" {
		extra["provider"] = msg.Provider
	}
	if msg.StopReason != "" {
		extra["stop_reason"] = msg.StopReason
	}
	if msg.ErrorMessage != "" {
		extra["error"] = msg.ErrorMessage
	}
	if msg.Usage != nil {
		extra["input_tokens"] = msg.Usage.Input
		extra["output_tokens"] = msg.Usage.Output
		extra["cache_read"] = msg.Usage.CacheRead
		extra["cache_write"] = msg.Usage.CacheWrite
		extra["cost_usd"] = msg.Usage.Cost.Total
	}
	return extra
}

// recordOperation appends one unified operation record and updates the
// session aggregate used by the summary index.
func (tr *sessionTrace) recordOperation(kind, name string, startMs, durationMs int64, success bool, extra map[string]any) {
	if tr == nil {
		return
	}
	if durationMs < 0 {
		durationMs = 0
	}
	if startMs < 0 {
		startMs = 0
	}
	fields := map[string]any{
		"kind":        kind,
		"name":        name,
		"start_ms":    startMs,
		"duration_ms": durationMs,
		"success":     success,
	}
	for k, v := range extra {
		if _, exists := fields[k]; !exists {
			fields[k] = v
		}
	}
	tr.mu.Lock()
	key := kind + "\x00" + name
	stat := tr.opStats[key]
	if stat == nil {
		stat = &traceOpStat{Kind: kind, Name: name}
		tr.opStats[key] = stat
	}
	stat.Count++
	if !success {
		stat.Failures++
	}
	stat.TotalMs += durationMs
	if durationMs > stat.MaxMs {
		stat.MaxMs = durationMs
	}
	if setup, _ := extra["setup"].(bool); setup {
		stat.Setup++
	}
	if kind == "task" {
		tr.taskCalls++
		tr.taskTimeMs += durationMs
		if !success {
			tr.taskFailures++
		}
		prompt, _ := extra["prompt"].(string)
		tr.tasks = append(tr.tasks, traceTask{
			StartMs: startMs, DurationMs: durationMs, Success: success, Prompt: prompt,
		})
		if len(tr.tasks) > 200 {
			tr.tasks = tr.tasks[len(tr.tasks)-200:]
		}
	}
	tr.mu.Unlock()
	tr.note("operation", fields)
}

// recordOperationEvent derives request, turn and task spans from Pi events.
// Raw events remain in the trace alongside these normalized operations.
func (tr *sessionTrace) recordOperationEvent(ev sweet.Record) {
	if tr == nil {
		return
	}
	now := tr.elapsedMs()
	switch ev.Type {
	case "turn_start":
		tr.mu.Lock()
		tr.turnStartMs = now
		if tr.requestStartMs < 0 {
			tr.requestStartMs = now
		}
		tr.mu.Unlock()
	case "message_start":
		var msg traceMessage
		if json.Unmarshal(ev.Message, &msg) == nil && msg.Role == "assistant" {
			tr.mu.Lock()
			if tr.requestStartMs < 0 {
				tr.requestStartMs = now
			}
			tr.mu.Unlock()
		}
	case "message_end":
		var msg traceMessage
		if json.Unmarshal(ev.Message, &msg) != nil || msg.Role != "assistant" {
			return
		}
		tr.mu.Lock()
		start := tr.requestStartMs
		tr.requestStartMs = -1
		tr.mu.Unlock()
		if start < 0 {
			start = now
		}
		name := msg.Model
		if name == "" {
			name = "request"
		}
		tr.recordOperation("request", name, start, now-start, stopSucceeded(msg.StopReason, msg.ErrorMessage), messageUsageExtra(msg))
	case "turn_end":
		var msg traceMessage
		_ = json.Unmarshal(ev.Message, &msg)
		tr.mu.Lock()
		start := tr.turnStartMs
		tr.turnStartMs = -1
		tr.mu.Unlock()
		if start < 0 {
			start = now
		}
		extra := messageUsageExtra(msg)
		delete(extra, "input_tokens")
		delete(extra, "output_tokens")
		delete(extra, "cache_read")
		delete(extra, "cache_write")
		delete(extra, "cost_usd")
		tr.recordOperation("turn", "turn", start, now-start, stopSucceeded(msg.StopReason, msg.ErrorMessage), extra)
	case "agent_settled":
		tr.mu.Lock()
		start := tr.taskStartMs
		prompt := tr.taskPrompt
		tr.taskStartMs = -1
		tr.taskPrompt = ""
		tr.mu.Unlock()
		if start < 0 {
			return
		}
		extra := map[string]any{"prompt": truncate(strings.TrimSpace(prompt), 240)}
		if ev.Aborted {
			extra["error"] = "aborted"
		}
		tr.recordOperation("task", "task", start, now-start, !ev.Aborted, extra)
	}
}

// writeSummary appends one compact session summary line for Gexi's stats view,
// so it can aggregate history without re-reading every raw trace.
func (tr *sessionTrace) writeSummary() {
	if tr == nil || tr.dir == "" {
		return
	}
	tr.mu.Lock()
	ops := make(map[string]map[string]any, len(tr.opStats))
	for _, st := range tr.opStats {
		entry := map[string]any{
			"kind":     st.Kind,
			"name":     st.Name,
			"count":    st.Count,
			"failures": st.Failures,
			"total_ms": st.TotalMs,
			"max_ms":   st.MaxMs,
		}
		if st.Setup > 0 {
			entry["setup"] = st.Setup
		}
		ops[st.Kind+"/"+st.Name] = entry
	}
	tasks := append([]traceTask(nil), tr.tasks...)
	taskCalls, taskFailures, taskTimeMs := tr.taskCalls, tr.taskFailures, tr.taskTimeMs
	tr.mu.Unlock()
	rec := map[string]any{
		"type":          "session_summary",
		"trace_file":    filepath.Base(tr.path),
		"mode":          tr.mode,
		"version":       tr.version,
		"started_at":    tr.t0.Format(time.RFC3339Nano),
		"elapsed_ms":    tr.elapsedMs(),
		"task_calls":    taskCalls,
		"task_failures": taskFailures,
		"task_time_ms":  taskTimeMs,
		"operations":    ops,
		"tasks":         tasks,
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(tr.dir, "summary.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = f.Write(append(data, '\n'))
	_ = f.Close()
}
