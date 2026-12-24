package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

// traceOpStat is one operation group's aggregate for a session.
type traceOpStat struct {
	Kind           string
	Name           string
	Count          int
	Failures       int
	Recovered      int
	Interruptions  int
	Setup          int
	TotalMs        int64
	MaxMs          int64
	LastError      string
	FailureKinds   map[string]int
	RootTools      map[string]int
	FailureSamples []traceFailureSample
}

// traceFailureSample keeps a bounded, redacted sample of a failed operation so
// the stats view can still explain an error after the raw trace is gone.
type traceFailureSample struct {
	At          string `json:"at"`
	FailureKind string `json:"failure_kind"`
	Tool        string `json:"tool,omitempty"`
	Error       string `json:"error,omitempty"`
}

var failureSampleSecretRE = regexp.MustCompile(`(?i)\b(password|passwd|pwd|token|secret|authorization)\b\s*([:=])\s*[^\s,;]+`)

type tracePendingRetry struct {
	key         string
	failureKind string
}

func redactFailureSampleError(msg string) string {
	return failureSampleSecretRE.ReplaceAllString(msg, "$1$2[REDACTED]")
}

func isInterruptionKind(kind string) bool {
	return kind == "user_aborted" || kind == "unsettled"
}

// classifyFailure turns tool and runtime errors into stable buckets while the
// raw error stays on the operation for drilling down.
func classifyFailure(kind, msg string) string {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "operation was aborted") || strings.Contains(lower, "script aborted") || lower == "aborted" || strings.Contains(lower, "cancelled") || strings.Contains(lower, "canceled"):
		return "user_aborted"
	case strings.Contains(lower, "trace closed before settle"):
		return "unsettled"
	case strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout"):
		return "timeout"
	case strings.HasPrefix(kind, "tool:codemode") && isCodemodeBuildError(lower):
		// A script that never compiled is a different problem from one that ran
		// and failed: the model could not even produce valid Go, so counting
		// both as script_error hides which failure mode is recurring.
		return "script_build_error"
	case strings.HasPrefix(kind, "tool:codemode"):
		// A codemode script prints the output of every command it ran, so its
		// error body almost always contains "exit code 1" or "--- FAIL" even
		// when the script itself is fine. Classifying on that text buried about
		// a fifth of codemode failures under verification_failed, so a codemode
		// failure is decided by the tool that failed, not by text in its output.
		return "script_error"
	case strings.Contains(lower, "validation failed") || strings.Contains(lower, "missing required") || strings.Contains(lower, "could not find the exact text") || strings.Contains(lower, "invalid timeout") || strings.Contains(lower, "usage:"):
		return "validation"
	case strings.Contains(lower, "enoent") || strings.Contains(lower, "no such file") || strings.Contains(lower, "modulenotfound") || strings.Contains(lower, "command not found"):
		return "environment"
	case strings.Contains(lower, "--- fail") || strings.Contains(lower, "fail\t") || strings.Contains(lower, "build failed") || strings.Contains(lower, "failed to compile") || strings.Contains(lower, "exit code 1"):
		return "verification_failed"
	case kind == "request" || kind == "turn":
		return "provider_error"
	case strings.Contains(lower, "script failed") || strings.Contains(lower, "script error"):
		return "script_error"
	case strings.HasPrefix(kind, "tool:"):
		return "tool_error"
	default:
		return "unknown"
	}
}

// isCodemodeBuildError reports whether a codemode failure came from the build
// step rather than from the script running. The messages are codemode's own:
// "Script failed to build in Xs" and the package-clause misdetection that older
// builds report as a compiler error.
func isCodemodeBuildError(lower string) bool {
	if strings.Contains(lower, "script failed to build") {
		return true
	}
	if strings.Contains(lower, "script failed before running") {
		return true
	}
	return strings.Contains(lower, "expected '"+"package"+"'")
}

func messageFailureKind(msg traceMessage) string {
	if msg.StopReason == "aborted" {
		return "user_aborted"
	}
	return classifyFailure("request", msg.ErrorMessage)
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
	FailureKind     string  `json:"failure_kind,omitempty"`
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
		failureKind, _ := fields["failure_kind"].(string)
		if strings.TrimSpace(failureKind) == "" {
			msg, _ := fields["error"].(string)
			failureKind = classifyFailure(kind, msg)
			fields["failure_kind"] = failureKind
		}
		if stat.FailureKinds == nil {
			stat.FailureKinds = map[string]int{}
		}
		stat.FailureKinds[failureKind]++
		if root, _ := fields["root_tool"].(string); strings.TrimSpace(root) != "" {
			if stat.RootTools == nil {
				stat.RootTools = map[string]int{}
			}
			stat.RootTools[root]++
		}
		if isInterruptionKind(failureKind) {
			stat.Interruptions++
			tr.interruptions++
		} else {
			stat.Failures++
			msg, _ := fields["error"].(string)
			if strings.TrimSpace(msg) != "" {
				stat.LastError = truncate(strings.TrimSpace(msg), 240)
			} else if stat.LastError == "" {
				stat.LastError = failureKind
			}
			if len(stat.FailureSamples) < 5 {
				sampleMsg := strings.TrimSpace(msg)
				if sampleMsg == "" {
					sampleMsg = failureKind
				}
				tool := strings.TrimSpace(kind + "/" + name)
				if root, _ := fields["root_tool"].(string); strings.TrimSpace(root) != "" {
					tool = strings.TrimSpace(root)
				}
				stat.FailureSamples = append(stat.FailureSamples, traceFailureSample{
					At:          time.Now().UTC().Format(time.RFC3339),
					FailureKind: failureKind,
					Tool:        tool,
					Error:       truncate(redactFailureSampleError(sampleMsg), 300),
				})
			}
			if kind == "request" || kind == "turn" {
				tr.pendingRetry = append(tr.pendingRetry, tracePendingRetry{key: key, failureKind: failureKind})
			}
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
		failureKind, _ := fields["failure_kind"].(string)
		if !success && !isInterruptionKind(failureKind) {
			tr.taskFailures++
		}
		prompt, _ := extra["prompt"].(string)
		errMsg, _ := extra["error"].(string)
		tr.tasks = append(tr.tasks, traceTask{
			StartMs: startMs, DurationMs: durationMs, Success: success, Prompt: prompt,
			Error: errMsg, FailureKind: failureKind, InputTokens: tr.taskInputTokens, OutputTokens: tr.taskOutputTokens,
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

// recoverPendingRetriesLocked moves failed request/turn attempts covered by
// a successful auto retry from failures to recovered. Raw trace events keep
// the failed attempt; summary failures count only what still needs attention.
func (tr *sessionTrace) recoverPendingRetriesLocked() {
	for _, p := range tr.pendingRetry {
		st := tr.opStats[p.key]
		if st == nil || st.Failures <= 0 {
			continue
		}
		st.Failures--
		st.Recovered++
		if st.FailureKinds != nil && st.FailureKinds[p.failureKind] > 0 {
			st.FailureKinds[p.failureKind]--
			if st.FailureKinds[p.failureKind] == 0 {
				delete(st.FailureKinds, p.failureKind)
			}
		}
		for i := len(st.FailureSamples) - 1; i >= 0; i-- {
			if st.FailureSamples[i].FailureKind == p.failureKind {
				st.FailureSamples = append(st.FailureSamples[:i], st.FailureSamples[i+1:]...)
				break
			}
		}
		if st.Failures == 0 {
			st.LastError = ""
		}
	}
	tr.pendingRetry = nil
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
		if !tr.retryActive {
			tr.pendingRetry = nil
		}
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
		success := stopSucceeded(msg.StopReason, msg.ErrorMessage)
		extra := messageUsageExtra(msg)
		if !success {
			extra["failure_kind"] = messageFailureKind(msg)
		}
		tr.recordOperation("request", name, start, now-start, success, extra)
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
		success := stopSucceeded(msg.StopReason, msg.ErrorMessage)
		if !success {
			extra["failure_kind"] = messageFailureKind(msg)
		}
		tr.recordOperation("turn", "turn", start, now-start, success, extra)
	case "auto_retry_start":
		tr.mu.Lock()
		tr.retryActive = true
		tr.mu.Unlock()
	case "auto_retry_end":
		tr.mu.Lock()
		if ev.Success && tr.retryActive {
			tr.recoverPendingRetriesLocked()
		} else {
			tr.pendingRetry = nil
		}
		tr.retryActive = false
		tr.mu.Unlock()
	case "agent_settled":
		tr.mu.Lock()
		start := tr.taskStartMs
		prompt := tr.taskPrompt
		tr.taskStartMs = -1
		tr.taskPrompt = ""
		tr.pendingRetry = nil
		tr.retryActive = false
		tr.mu.Unlock()
		if start < 0 {
			return
		}
		extra := map[string]any{"prompt": truncate(strings.TrimSpace(prompt), 240)}
		if ev.Aborted {
			extra["error"] = "aborted"
			extra["failure_kind"] = "user_aborted"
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
		if st.Recovered > 0 {
			entry["recovered"] = st.Recovered
		}
		if st.Interruptions > 0 {
			entry["interruptions"] = st.Interruptions
		}
		if st.LastError != "" {
			entry["last_error"] = st.LastError
		}
		if len(st.FailureKinds) > 0 {
			entry["failure_kinds"] = st.FailureKinds
		}
		if len(st.RootTools) > 0 {
			entry["root_tools"] = st.RootTools
		}
		if len(st.FailureSamples) > 0 {
			entry["failure_samples"] = st.FailureSamples
		}
		ops[st.Kind+"/"+st.Name] = entry
	}
	tasks := append([]traceTask(nil), tr.tasks...)
	taskCalls, taskFailures, taskTimeMs := tr.taskCalls, tr.taskFailures, tr.taskTimeMs
	interruptions := tr.interruptions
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
		"runtime":          tr.runtime,
		"started_at":       tr.t0.Format(time.RFC3339Nano),
		"elapsed_ms":       tr.elapsedMs(),
		"open":             isOpen,
		"task_calls":       taskCalls,
		"task_failures":    taskFailures,
		"interruptions":    interruptions,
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
