package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

// sessionTrace writes a JSONL record of everything a Sweet session sees:
// every Pi RPC event, every user prompt or control action, derived turn
// summaries, and copies of subagent transcripts. Logs are cheap next to the
// tokens they describe, and they make runs comparable offline.
//
// Logs live under the Sweet install root (or SWEET_LOG_DIR) and are always on
// unless SWEET_LOG=0. Tests point SWEET_LOG_DIR at a temporary directory.
type traceToolStart struct {
	tMs    int64
	name   string
	parent string
	setup  bool
}

type sessionTrace struct {
	mu      sync.Mutex
	f       *os.File
	dir     string
	name    string
	path    string
	mode    string
	version string
	t0      time.Time
	seq     int
	closed  bool

	toolStarts     map[string]traceToolStart
	nestedFailures map[string]string // parent tool call id -> first failing nested tool
	toolCalls      int
	toolTimeMs     int64
	setupCalls     int
	setupTimeMs    int64

	opStats        map[string]*traceOpStat
	tasks          []traceTask
	taskStartMs    int64
	taskPrompt     string
	requestStartMs int64
	turnStartMs    int64
	taskCalls      int
	taskFailures   int
	interruptions  int
	taskTimeMs     int64

	// Usage and latency accounting for the session and the active task.
	requests         int
	inputTokens      int
	outputTokens     int
	cacheRead        int
	cacheWrite       int
	reasoningTokens  int
	costUSD          float64
	requestDurations []int64
	taskRequests     int
	taskInputTokens  int
	taskOutputTokens int
	taskCacheRead    int
	taskCacheWrite   int
	taskReasoning    int
	taskCostUSD      float64
	lastSummaryAt    time.Time
}

func traceDir() string {
	if v := strings.TrimSpace(os.Getenv("SWEET_LOG_DIR")); v != "" {
		return v
	}
	root, err := sweet.DefaultInstallRoot()
	if err != nil || root == "" {
		return ""
	}
	return filepath.Join(root, "logs")
}

// newSessionTrace opens a trace file for one session. A failure to create the
// log never stops the session: it just returns nil and logging is skipped.
func newSessionTrace(mode string) *sessionTrace {
	if strings.TrimSpace(os.Getenv("SWEET_LOG")) == "0" {
		return nil
	}
	dir := traceDir()
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil
	}
	now := time.Now()
	name := fmt.Sprintf("%s-%d-%s", now.Format("20060102-150405"), os.Getpid(), mode)
	path := filepath.Join(dir, name+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil
	}
	tr := &sessionTrace{
		f: f, dir: dir, name: name, path: path, mode: mode, version: sweet.Version, t0: now,
		toolStarts: map[string]traceToolStart{}, nestedFailures: map[string]string{}, opStats: map[string]*traceOpStat{},
		taskStartMs: -1, requestStartMs: -1, turnStartMs: -1,
	}
	cwd, _ := os.Getwd()
	tr.write(map[string]any{
		"type":    "trace_start",
		"time":    now.Format(time.RFC3339Nano),
		"mode":    mode,
		"version": sweet.Version,
		"pid":     os.Getpid(),
		"argv":    os.Args,
		"cwd":     cwd,
	})
	return tr
}

// Path is the trace file's path, or "" when logging is off.
func (tr *sessionTrace) Path() string {
	if tr == nil {
		return ""
	}
	return tr.path
}

func (tr *sessionTrace) write(v any) {
	if tr == nil {
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.closed {
		return
	}
	_, _ = tr.f.Write(append(data, '\n'))
}

func (tr *sessionTrace) elapsedMs() int64 {
	if tr == nil {
		return 0
	}
	return time.Since(tr.t0).Milliseconds()
}

// note records a Sweet-side action or derived metric.
func (tr *sessionTrace) note(kind string, fields map[string]any) {
	if tr == nil {
		return
	}
	now := tr.elapsedMs()
	if kind == "user_prompt" {
		prompt, _ := fields["text"].(string)
		tr.mu.Lock()
		if tr.taskStartMs < 0 {
			tr.taskStartMs = now
			tr.taskPrompt = prompt
			tr.taskRequests = 0
			tr.taskInputTokens = 0
			tr.taskOutputTokens = 0
			tr.taskCacheRead = 0
			tr.taskCacheWrite = 0
			tr.taskReasoning = 0
			tr.taskCostUSD = 0
		}
		tr.mu.Unlock()
	}
	rec := map[string]any{
		"type": kind,
		"t_ms": now,
	}
	for k, v := range fields {
		if k == "type" || k == "t_ms" {
			continue
		}
		rec[k] = v
	}
	tr.write(rec)
}

// event records one Pi RPC event verbatim. Raw is the original JSONL line, so
// fields this front end does not understand still land in the log.
func (tr *sessionTrace) event(ev sweet.Record) {
	if tr == nil {
		return
	}
	tr.mu.Lock()
	tr.seq++
	seq := tr.seq
	tr.mu.Unlock()
	raw := ev.Raw
	if len(raw) == 0 {
		data, err := json.Marshal(ev)
		if err != nil {
			return
		}
		raw = data
	}
	tr.write(map[string]any{
		"type":  "event",
		"seq":   seq,
		"t_ms":  tr.elapsedMs(),
		"event": json.RawMessage(raw),
	})
	tr.recordToolEvent(ev)
	tr.recordOperationEvent(ev)
	if ev.Type == "tool_execution_end" && ev.ToolName == "subagent" {
		tr.archiveSubagentTranscripts(ev.Result)
	}
}

// recordToolEvent derives one tool_timing record per tool execution: duration,
// parent call, error flag and whether a bash command was install/download
// setup. Top-level durations feed tool_time_ms; leaf bash setup durations feed
// setup_time_ms, so callers can see how much of a run went to setup work.
func (tr *sessionTrace) recordToolEvent(ev sweet.Record) {
	if tr == nil {
		return
	}
	switch ev.Type {
	case "tool_execution_start":
		if ev.ToolCallID == "" {
			return
		}
		start := traceToolStart{tMs: tr.elapsedMs(), name: ev.ToolName, parent: ev.ParentToolCallID}
		if ev.ToolName == "bash" {
			start.setup = isSetupCommand(commandFromArgs(ev.Args))
		}
		tr.mu.Lock()
		tr.toolStarts[ev.ToolCallID] = start
		tr.mu.Unlock()
	case "tool_execution_end":
		now := tr.elapsedMs()
		tr.mu.Lock()
		start, ok := tr.toolStarts[ev.ToolCallID]
		if ok {
			delete(tr.toolStarts, ev.ToolCallID)
		}
		tr.mu.Unlock()
		duration := ev.DurationMs
		if duration <= 0 && ok && now >= start.tMs {
			duration = now - start.tMs
		}
		name, parent, setup := ev.ToolName, ev.ParentToolCallID, false
		if ok {
			if name == "" {
				name = start.name
			}
			if parent == "" {
				parent = start.parent
			}
			setup = start.setup
		}
		tr.mu.Lock()
		tr.toolCalls++
		if parent == "" {
			tr.toolTimeMs += duration
		}
		if setup {
			tr.setupCalls++
			tr.setupTimeMs += duration
		}
		if ev.IsError && parent != "" {
			if tr.nestedFailures == nil {
				tr.nestedFailures = map[string]string{}
			}
			if _, exists := tr.nestedFailures[parent]; !exists {
				tr.nestedFailures[parent] = name
			}
		}
		tr.mu.Unlock()
		startMs := now - duration
		if ok {
			startMs = start.tMs
		}
		if startMs < 0 {
			startMs = 0
		}
		tr.note("tool_timing", map[string]any{
			"tool":                name,
			"tool_call_id":        ev.ToolCallID,
			"parent_tool_call_id": parent,
			"duration_ms":         duration,
			"is_error":            ev.IsError,
			"setup":               setup,
		})
		if parent == "" {
			// Nested calls (codemode's bash/read/edit/...) are already part of
			// their parent's duration; recording them too would double-count
			// both calls and time in the stats view. Their failing tool name is
			// attached to the parent as root_tool instead.
			tr.mu.Lock()
			rootTool := tr.nestedFailures[ev.ToolCallID]
			delete(tr.nestedFailures, ev.ToolCallID)
			tr.mu.Unlock()
			extra := map[string]any{
				"tool_call_id":        ev.ToolCallID,
				"parent_tool_call_id": parent,
				"setup":               setup,
			}
			if ev.IsError {
				errText := toolErrorText(ev.Result)
				extra["error"] = errText
				extra["failure_kind"] = classifyFailure("tool:"+name, errText)
				if rootTool != "" {
					extra["root_tool"] = rootTool
				}
			}
			tr.recordOperation("tool", name, startMs, duration, !ev.IsError, extra)
		}
	}
}

// archiveSubagentTranscripts copies the child transcripts pi-subagents names
// in its final result, because those files live in a temp folder that may be
// cleaned up before the run is analyzed.
func (tr *sessionTrace) archiveSubagentTranscripts(raw json.RawMessage) {
	if tr == nil || len(raw) == 0 {
		return
	}
	var payload struct {
		Details struct {
			RunID   string `json:"runId"`
			Results []struct {
				Index         int    `json:"index"`
				Agent         string `json:"agent"`
				ArtifactPaths struct {
					TranscriptPath string `json:"transcriptPath"`
				} `json:"artifactPaths"`
			} `json:"results"`
		} `json:"details"`
	}
	if json.Unmarshal(raw, &payload) != nil || len(payload.Details.Results) == 0 {
		return
	}
	dir := filepath.Join(tr.dir, "subagents", tr.name)
	for _, res := range payload.Details.Results {
		src := res.ArtifactPaths.TranscriptPath
		if src == "" {
			continue
		}
		data, err := os.ReadFile(src)
		if err != nil {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			continue
		}
		agent := res.Agent
		if agent == "" {
			agent = "subagent"
		}
		dst := filepath.Join(dir, fmt.Sprintf("%s-%d-%s.jsonl", payload.Details.RunID, res.Index, agent))
		_ = os.WriteFile(dst, data, 0o644)
	}
}

func (tr *sessionTrace) close() {
	if tr == nil {
		return
	}
	tr.mu.Lock()
	start := tr.taskStartMs
	prompt := tr.taskPrompt
	tr.taskStartMs = -1
	tr.taskPrompt = ""
	tr.mu.Unlock()
	if start >= 0 {
		tr.recordOperation("task", "task", start, tr.elapsedMs()-start, false, map[string]any{
			"prompt":       truncate(strings.TrimSpace(prompt), 240),
			"error":        "trace closed before settle",
			"failure_kind": "unsettled",
		})
	}
	tr.mu.Lock()
	toolCalls, toolTimeMs := tr.toolCalls, tr.toolTimeMs
	setupCalls, setupTimeMs := tr.setupCalls, tr.setupTimeMs
	taskCalls, taskFailures, taskTimeMs := tr.taskCalls, tr.taskFailures, tr.taskTimeMs
	tr.mu.Unlock()
	tr.note("trace_end", map[string]any{
		"elapsed_ms":    tr.elapsedMs(),
		"tool_calls":    toolCalls,
		"tool_time_ms":  toolTimeMs,
		"setup_calls":   setupCalls,
		"setup_time_ms": setupTimeMs,
		"task_calls":    taskCalls,
		"task_failures": taskFailures,
		"task_time_ms":  taskTimeMs,
	})
	tr.writeSummary()
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.closed {
		return
	}
	tr.closed = true
	_ = tr.f.Close()
}
