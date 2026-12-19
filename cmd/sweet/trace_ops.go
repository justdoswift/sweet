package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

// traceOpStat is one operation group's aggregate for a session.
type traceOpStat struct {
	Kind      string
	Name      string
	Count     int
	Failures  int
	Setup     int
	TotalMs   int64
	MaxMs     int64
	LastError string
}

// traceTask is one user prompt → agent_settled task span.
type traceTask struct {
	StartMs         int64   `json:"start_ms"`
	DurationMs      int64   `json:"duration_ms"`
	Success         bool    `json:"success"`
	Prompt          string  `json:"prompt,omitempty"`
	Error           string  `json:"error,omitempty"`
	InputTokens     int     `json:"input_tokens,omitempty"`
	OutputTokens    int     `json:"output_tokens,omitempty"`
	CacheRead       int     `json:"cache_read,omitempty"`
	CacheWrite      int     `json:"cache_write,omitempty"`
	ReasoningTokens int     `json:"reasoning_tokens,omitempty"`
	CostUSD         float64 `json:"cost_usd,omitempty"`
	Requests        int     `json:"requests,omitempty"`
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
		Reasoning  int `json:"reasoning"`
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
		extra["reasoning_tokens"] = msg.Usage.Reasoning
		extra["cost_usd"] = msg.Usage.Cost.Total
	}
	return extra
}

// toolErrorText extracts the first text block of a failed tool result so the
// summary can carry a short reason without copying the whole trace.
func toolErrorText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var res struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return ""
	}
	for _, c := range res.Content {
		if s := strings.TrimSpace(c.Text); s != "" {
			return truncate(s, 240)
		}
	}
	return ""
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
		if msg, _ := fields["error"].(string); strings.TrimSpace(msg) != "" {
			stat.LastError = truncate(strings.TrimSpace(msg), 240)
		} else if stat.LastError == "" {
			stat.LastError = "failed"
		}
	}
	stat.TotalMs += durationMs
	if durationMs > stat.MaxMs {
		stat.MaxMs = durationMs
	}
	if setup, _ := extra["setup"].(bool); setup {
		stat.Setup++
	}
	if kind == "request" {
		tr.requests++
		tr.requestDurations = append(tr.requestDurations, durationMs)
		inTask := tr.taskStartMs >= 0
		if inTask {
			tr.taskRequests++
		}
		if v, ok := fields["input_tokens"].(int); ok {
			tr.inputTokens += v
			if inTask {
				tr.taskInputTokens += v
			}
		}
		if v, ok := fields["output_tokens"].(int); ok {
			tr.outputTokens += v
			if inTask {
				tr.taskOutputTokens += v
			}
		}
		if v, ok := fields["cache_read"].(int); ok {
			tr.cacheRead += v
			if inTask {
				tr.taskCacheRead += v
			}
		}
		if v, ok := fields["cache_write"].(int); ok {
			tr.cacheWrite += v
			if inTask {
				tr.taskCacheWrite += v
			}
		}
		if v, ok := fields["reasoning_tokens"].(int); ok {
			tr.reasoningTokens += v
			if inTask {
				tr.taskReasoning += v
			}
		}
		if v, ok := fields["cost_usd"].(float64); ok {
			tr.costUSD += v
			if inTask {
				tr.taskCostUSD += v
			}
		}
	}
	if kind == "task" {
		tr.taskCalls++
		tr.taskTimeMs += durationMs
		if !success {
			tr.taskFailures++
		}
		prompt, _ := extra["prompt"].(string)
		errMsg, _ := extra["error"].(string)
		tr.tasks = append(tr.tasks, traceTask{
			StartMs: startMs, DurationMs: durationMs, Success: success, Prompt: prompt,
			Error: errMsg, InputTokens: tr.taskInputTokens, OutputTokens: tr.taskOutputTokens,
			CacheRead: tr.taskCacheRead, CacheWrite: tr.taskCacheWrite,
			ReasoningTokens: tr.taskReasoning, CostUSD: tr.taskCostUSD, Requests: tr.taskRequests,
		})
		tr.taskInputTokens, tr.taskOutputTokens = 0, 0
		tr.taskCacheRead, tr.taskCacheWrite, tr.taskReasoning = 0, 0, 0
		tr.taskCostUSD, tr.taskRequests = 0, 0
		if len(tr.tasks) > 200 {
			tr.tasks = tr.tasks[len(tr.tasks)-200:]
		}
	}
	tr.mu.Unlock()
	tr.note("operation", fields)
	if kind == "task" {
		tr.maybeWriteSummary(0)
	}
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

// maybeWriteSummary appends a new snapshot of the session summary when the
// interval has elapsed. Snapshots carry the same trace_file, so Gexi keeps the
// latest one and an in-progress or crashed session is still visible.
func (tr *sessionTrace) maybeWriteSummary(interval time.Duration) {
	if tr == nil || tr.dir == "" {
		return
	}
	tr.mu.Lock()
	if interval > 0 && !tr.lastSummaryAt.IsZero() && time.Since(tr.lastSummaryAt) < interval {
		tr.mu.Unlock()
		return
	}
	tr.lastSummaryAt = time.Now()
	tr.mu.Unlock()
	tr.writeSummary(true)
}

func percentile95(samples []int64) int64 {
	if len(samples) == 0 {
		return 0
	}
	values := append([]int64(nil), samples...)
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	index := (len(values)*95+99)/100 - 1
	if index < 0 {
		index = 0
	}
	if index >= len(values) {
		index = len(values) - 1
	}
	return values[index]
}

// writeSummary appends one compact session summary line for Gexi's stats view,
// so it can aggregate history without re-reading every raw trace. Passing open
// writes an in-progress snapshot; close writes the final closed summary.
func (tr *sessionTrace) writeSummary(open ...bool) {
	if tr == nil || tr.dir == "" {
		return
	}
	isOpen := len(open) > 0 && open[0]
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
		if st.LastError != "" {
			entry["last_error"] = st.LastError
		}
		ops[st.Kind+"/"+st.Name] = entry
	}
	tasks := append([]traceTask(nil), tr.tasks...)
	taskCalls, taskFailures, taskTimeMs := tr.taskCalls, tr.taskFailures, tr.taskTimeMs
	requests := tr.requests
	inputTokens, outputTokens := tr.inputTokens, tr.outputTokens
	cacheRead, cacheWrite, reasoningTokens := tr.cacheRead, tr.cacheWrite, tr.reasoningTokens
	costUSD := tr.costUSD
	durations := append([]int64(nil), tr.requestDurations...)
	tr.mu.Unlock()
	rec := map[string]any{
		"type":             "session_summary",
		"trace_file":       filepath.Base(tr.path),
		"mode":             tr.mode,
		"version":          tr.version,
		"started_at":       tr.t0.Format(time.RFC3339Nano),
		"elapsed_ms":       tr.elapsedMs(),
		"open":             isOpen,
		"task_calls":       taskCalls,
		"task_failures":    taskFailures,
		"task_time_ms":     taskTimeMs,
		"requests":         requests,
		"input_tokens":     inputTokens,
		"output_tokens":    outputTokens,
		"cache_read":       cacheRead,
		"cache_write":      cacheWrite,
		"reasoning_tokens": reasoningTokens,
		"cost_usd":         costUSD,
		"request_p95_ms":   percentile95(durations),
		"operations":       ops,
		"tasks":            tasks,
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
