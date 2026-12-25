package sweetharness

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

const (
	maxTimeoutS        = 24 * 3600
	killGrace          = 2 * time.Second
	editSnippetChars   = 3000
	budgetReserveFrac  = 0.2
	setupBudgetFrac    = 0.25
	setupMaxFailures   = 2
	defaultBashTimeout = 300
	defaultMaxOutput   = 12000
)

func envNum(names []string, fallback float64) float64 {
	for _, n := range names {
		if v := envPositiveFloat(n); v > 0 {
			return v
		}
	}
	return fallback
}

func envName(names []string, fallback string) string {
	for _, n := range names {
		if v := strings.TrimSpace(os.Getenv(n)); v != "" {
			return v
		}
	}
	return fallback
}

func bashTimeoutS() float64 {
	return envNum([]string{"SWEET_BASH_TIMEOUT", "OPPI_BASH_TIMEOUT"}, defaultBashTimeout)
}
func maxOutputChars() int {
	return int(envNum([]string{"SWEET_MAX_OUTPUT_CHARS", "OPPI_MAX_OUTPUT_CHARS"}, defaultMaxOutput))
}
func outputDir() string {
	return envName([]string{"SWEET_OUTPUT_DIR", "OPPI_OUTPUT_DIR"}, "/tmp/sweet-output")
}

var setupCommandRe = regexp.MustCompile("(?i)(?:^|[;&|]\\s*|\\n\\s*)(?:sudo\\s+)?(?:apt-get|apt|pip3?|python3?\\s+-m\\s+pip|npm|pnpm|yarn|brew|cargo|go|gem|composer|bundle|nvm|rustup)\\s+(?:install|ci|add|update|upgrade)\\b|(?:^|[;&|]\\s*|\\n\\s*)(?:sudo\\s+)?uv\\s+(?:pip\\s+)?(?:install|add)\\b|(?:^|[;&|]\\s*|\\n\\s*)(?:sudo\\s+)?git\\s+clone\\b|(?:^|[;&|]\\s*|\\n\\s*)(?:sudo\\s+)?(?:curl|wget)\\b")

type budgetState struct {
	mu            sync.Mutex
	startedAt     time.Time
	setupSeconds  float64
	setupFailures int
}

var budget = &budgetState{startedAt: time.Now()}

func (b *budgetState) reset() {
	b.mu.Lock()
	b.startedAt = time.Now()
	b.setupSeconds = 0
	b.setupFailures = 0
	b.mu.Unlock()
}

type budgetSnapshotT struct {
	budget, elapsed, remaining, reserve float64
}

func (b *budgetState) snapshot() *budgetSnapshotT {
	budgetSec := envPositiveFloat("SWEET_TIME_BUDGET_SEC")
	if budgetSec <= 0 {
		return nil
	}
	b.mu.Lock()
	elapsed := time.Since(b.startedAt).Seconds()
	b.mu.Unlock()
	if elapsed < 0 {
		elapsed = 0
	}
	remaining := budgetSec - elapsed
	if remaining < 0 {
		remaining = 0
	}
	reserve := budgetSec * fractionEnv("SWEET_BUDGET_RESERVE_FRACTION", budgetReserveFrac)
	return &budgetSnapshotT{budget: budgetSec, elapsed: elapsed, remaining: remaining, reserve: reserve}
}

func fractionEnv(name string, fallback float64) float64 {
	raw, ok := os.LookupEnv(name)
	if !ok || strings.TrimSpace(raw) == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(f) || f < 0 || f >= 1 {
		return fallback
	}
	return f
}

func intEnv(name string, fallback int) int {
	f, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(name)), 64)
	if err != nil || f != math.Trunc(f) || f < 1 {
		return fallback
	}
	return int(f)
}

func formatSeconds(s float64) string {
	if s < 60 {
		return fmt.Sprintf("%.1fs", s)
	}
	return fmt.Sprintf("%dm%02ds", int(s/60), int(math.Round(math.Mod(s, 60))))
}

func budgetBlocked(text string, details map[string]any) sdk.ToolResult {
	d := map[string]any{"blocked": true}
	for k, v := range details {
		d[k] = v
	}
	return sdk.ToolResult{Content: text, Details: d, IsError: true}
}

// ---- argument aliasing ----

func aliasArgs(args map[string]any, m map[string]string) map[string]any {
	if args == nil {
		return nil
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = v
	}
	for from, to := range m {
		if v, ok := out[from]; ok {
			if _, exists := out[to]; !exists {
				out[to] = v
			}
			delete(out, from)
		}
	}
	return out
}

var pathAliases = map[string]string{"file_path": "path", "filePath": "path", "filename": "path", "file": "path", "absolute_path": "path"}

func requireArgs(tool string, args map[string]any, params map[string]string, order []string, required []string) error {
	if args == nil {
		return nil
	}
	var missing []string
	for _, name := range required {
		if _, ok := args[name]; !ok {
			missing = append(missing, "\""+name+"\"")
		}
	}
	if len(missing) == 0 {
		return nil
	}
	var unknown []string
	for k := range args {
		if _, ok := params[k]; !ok {
			unknown = append(unknown, "\""+k+"\"")
		}
	}
	var expected []string
	for _, name := range order {
		typ := params[name]
		req := "optional"
		for _, r := range required {
			if r == name {
				req = "required"
			}
		}
		expected = append(expected, fmt.Sprintf("%s (%s, %s)", name, typ, req))
	}
	msg := fmt.Sprintf("%s: missing required argument %s.", tool, strings.Join(missing, ", "))
	if len(unknown) > 0 {
		msg += fmt.Sprintf(" Unknown argument %s.", strings.Join(unknown, ", "))
	}
	msg += fmt.Sprintf(" %s takes: %s.", tool, strings.Join(expected, ", "))
	return errors.New(msg)
}

// ---- output shaping ----

func collapseCarriageReturns(text string) string {
	if !strings.Contains(text, "\r") {
		return text
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		parts := strings.Split(line, "\r")
		chosen := ""
		for j := len(parts) - 1; j >= 0; j-- {
			if parts[j] != "" {
				chosen = parts[j]
				break
			}
		}
		lines[i] = chosen
	}
	return strings.Join(lines, "\n")
}

func countLines(text string) int {
	if text == "" {
		return 0
	}
	n := strings.Count(text, "\n")
	if strings.HasSuffix(text, "\n") {
		return n
	}
	return n + 1
}

func truncateMiddle(text string, limit int, fullPath string) (string, bool) {
	if utf8.RuneCountInString(text) <= limit {
		return text, false
	}
	r := []rune(text)
	headBudget := limit / 3
	tailBudget := limit - headBudget
	headEnd := headBudget
	if idx := lastIndexRune(r, '\n', headBudget); idx >= 0 && idx >= headBudget/2 {
		headEnd = idx + 1
	}
	tailStart := len(r) - tailBudget
	if idx := indexRuneFrom(r, '\n', len(r)-tailBudget); idx >= 0 && idx-(len(r)-tailBudget) <= tailBudget/2 {
		tailStart = idx + 1
	}
	if tailStart < 0 {
		tailStart = 0
	}
	if tailStart > len(r) {
		tailStart = len(r)
	}
	head := string(r[:headEnd])
	tail := string(r[tailStart:])
	firstOmitted := countLines(head)
	if strings.HasSuffix(head, "\n") || head == "" {
		firstOmitted++
	}
	totalLines := countLines(text)
	lastOmitted := totalLines - countLines(tail)
	prevNL := tailStart > 0 && r[tailStart-1] == '\n'
	if !strings.HasPrefix(tail, "\n") && !prevNL {
		lastOmitted++
	}
	omittedChars := tailStart - headEnd
	where := ""
	if fullPath != "" {
		where = fmt.Sprintf(" Full output (%d lines): %s. Search it with grep -n PATTERN %s, or print a range with sed -n 'START,ENDp' %s.", totalLines, fullPath, fullPath, fullPath)
	}
	sep := "\n"
	if strings.HasSuffix(head, "\n") {
		sep = ""
	}
	marker := fmt.Sprintf("%s[... %d chars omitted (lines %d-%d of %d).%s ...]\n", sep, omittedChars, firstOmitted, maxInt(firstOmitted, lastOmitted), totalLines, where)
	return head + marker + tail, true
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func lastIndexRune(r []rune, ch rune, upto int) int {
	if upto > len(r) {
		upto = len(r)
	}
	for i := upto; i >= 0 && i < len(r); i-- {
		if r[i] == ch {
			return i
		}
	}
	return -1
}

func indexRuneFrom(r []rune, ch rune, from int) int {
	if from < 0 {
		from = 0
	}
	for i := from; i < len(r); i++ {
		if r[i] == ch {
			return i
		}
	}
	return -1
}

// ---- processes ----

var runCounter atomic.Int64

type shellRun struct {
	exitCode   int
	timedOut   bool
	aborted    bool
	seconds    float64
	output     string
	outputFile string
}

const backgroundWrapper = "__sweet_bg_cmd=\"$1\"; __sweet_bg_status=\"$2\"; shift 2; set --\n( eval \"$__sweet_bg_cmd\" )\n__sweet_bg_rc=$?\nprintf \"%s\\n\" \"$__sweet_bg_rc\" > \"$__sweet_bg_status\"\nexit \"$__sweet_bg_rc\""

type shellBackground struct {
	pid        int
	logFile    string
	statusFile string
}

func startShellBackground(command, cwd string) (*shellBackground, error) {
	dir := outputDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	base := fmt.Sprintf("bg-%d-%d", os.Getpid(), runCounter.Add(1))
	logFile := filepath.Join(dir, base+".log")
	statusFile := filepath.Join(dir, base+".status")
	f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("bash", "-c", backgroundWrapper, "bash", command, statusFile)
	cmd.Dir = cwd
	cmd.Env = os.Environ()
	cmd.Stdin = nil
	cmd.Stdout = f
	cmd.Stderr = f
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	_ = f.Close()
	if err != nil {
		_ = os.Remove(logFile)
		_ = os.Remove(statusFile)
		return nil, err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return &shellBackground{pid: pid, logFile: logFile, statusFile: statusFile}, nil
}

func backgroundExitCode(statusFile string) (int, bool) {
	raw, err := os.ReadFile(statusFile)
	if err != nil {
		return 0, false
	}
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return 0, false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

func stopForeground(pgid int, exited *atomic.Bool) {
	_ = syscall.Kill(-pgid, syscall.SIGINT)
	deadline := time.Now().Add(killGrace)
	for !exited.Load() && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !exited.Load() {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
}

func runShell(ctx sdk.Context, command, cwd string, timeoutS float64) *shellRun {
	dir := outputDir()
	_ = os.MkdirAll(dir, 0o755)
	outputFile := filepath.Join(dir, fmt.Sprintf("run-%d-%d.log", os.Getpid(), runCounter.Add(1)))
	f, err := os.OpenFile(outputFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return &shellRun{exitCode: 1, outputFile: outputFile, output: err.Error()}
	}
	started := time.Now()
	cmd := exec.Command("bash", "-c", command)
	cmd.Dir = cwd
	cmd.Env = os.Environ()
	cmd.Stdin = nil
	cmd.Stdout = f
	cmd.Stderr = f
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = f.Close()
		return &shellRun{exitCode: 127, outputFile: outputFile, output: err.Error()}
	}
	_ = f.Close()
	pgid := cmd.Process.Pid
	var exited atomic.Bool
	var timedOut, aborted atomic.Bool
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); exited.Store(true) }()
	timer := time.AfterFunc(time.Duration(timeoutS*float64(time.Second)), func() {
		timedOut.Store(true)
		stopForeground(pgid, &exited)
	})
	if ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				aborted.Store(true)
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
			case <-time.After(time.Duration(timeoutS*float64(time.Second)) + killGrace + time.Second):
			}
		}()
	}
	<-done
	timer.Stop()
	code := cmd.ProcessState.ExitCode()
	if code < 0 {
		code = -1
	}
	seconds := time.Since(started).Seconds()
	res := &shellRun{exitCode: code, timedOut: timedOut.Load(), aborted: aborted.Load(), seconds: seconds, outputFile: outputFile}
	// Read only what was written up to the exit.
	if info, err := os.Stat(outputFile); err == nil {
		buf := make([]byte, info.Size())
		if rf, err := os.Open(outputFile); err == nil {
			n, _ := io.ReadFull(rf, buf)
			res.output = string(buf[:n])
			_ = rf.Close()
		}
	}
	return res
}

// ---- tools ----

func registerSweetTools(e *sdk.Extension) {
	cwd, _ := os.Getwd()
	e.RegisterTool(bashToolDefinition())
	registerReadTool(e, cwd)
	registerEditTool(e, cwd)
	registerWriteTool(e, cwd)
	e.OnEvent(sdk.EventBeforeAgentStart, func(_ sdk.Context, _ map[string]any) (any, error) {
		budget.reset()
		return nil, nil
	})
}

func bashToolDefinition() sdk.ToolDefinition {
	timeoutS := bashTimeoutS()
	maxOut := maxOutputChars()
	desc := fmt.Sprintf("Run a bash command in a fresh shell in the working directory and return its combined stdout and stderr. Stopped after %vs unless timeout is set; background jobs (cmd > log 2>&1 &) keep running. Set background: true to start a long-running command detached and return immediately with pid, log_path and status_path instead of waiting. Output over %d chars keeps the start and end, and the full output is saved to a file.", timeoutS, maxOut)
	guidelines := []string{
		fmt.Sprintf("bash stops a foreground command after %vs by default; start long-running services in the background and they keep running after the call returns.", timeoutS),
		"Use tools.bash({command, background: true}) for commands that may take more than about 20s (builds, tests, releases, CI/Jenkins waits). It returns pid, log_path and status_path immediately. Do other independent work, then check each job at most once in a single short bash call (cat status_path; tail log_path); start all independent jobs first and check them together. Never wait with multi-minute sleep or polling loops (sleep 250, while kill -0, for i in $(seq ...)): do not wrap long commands in for/while sleep polling loops. Keep any explicit foreground wait under about 20s per call (sleep <= 20); if a loop is unavoidable, use an interval of at least 20s and one bounded pass rather than rapid polling.",
		"When iterating on edits, run only the affected tests/packages and keep caches enabled (for Go omit -count=1 while iterating); run the full suite once at the end on the final tree. Never rerun an unchanged full test or build after formatting, docs, or git-status checks.",
	}
	schema := sdk.Schema{
		"type": "object",
		"properties": map[string]any{
			"command":    map[string]any{"type": "string", "description": "Bash command to run"},
			"timeout":    map[string]any{"type": "number", "description": fmt.Sprintf("Seconds before a foreground command is stopped (default %v); ignored with background: true", timeoutS)},
			"background": map[string]any{"type": "boolean", "description": "Start detached and return immediately with pid, log_path and status_path instead of waiting for completion"},
		},
		"required": []any{"command"},
	}
	outputSchema := sdk.Schema{
		"type": "object",
		"properties": map[string]any{
			"output":            map[string]any{"type": "string", "description": "Combined stdout and stderr"},
			"truncated":         map[string]any{"type": "boolean"},
			"full_output_path":  map[string]any{"type": "string"},
			"exit_code":         map[string]any{"type": "number"},
			"wall_time_seconds": map[string]any{"type": "number"},
			"timed_out":         map[string]any{"type": "boolean"},
			"background":        map[string]any{"type": "boolean"},
			"pid":               map[string]any{"type": "number"},
			"log_path":          map[string]any{"type": "string"},
			"status_path":       map[string]any{"type": "string"},
			"running":           map[string]any{"type": "boolean"},
		},
	}
	prepare := func(args map[string]any) (map[string]any, error) {
		out := aliasArgs(args, map[string]string{"cmd": "command", "script": "command", "timeout_seconds": "timeout", "timeoutSeconds": "timeout", "timeout_sec": "timeout", "run_in_background": "background", "runInBackground": "background", "detached": "background"})
		if out != nil {
			if s, ok := out["timeout"].(string); ok && regexp.MustCompile("^[0-9]+(\\.[0-9]+)?$").MatchString(s) {
				if f, err := strconv.ParseFloat(s, 64); err == nil {
					out["timeout"] = f
				}
			}
			if s, ok := out["background"].(string); ok {
				if s == "true" {
					out["background"] = true
				} else if s == "false" {
					out["background"] = false
				}
			}
		}
		if err := requireArgs("bash", out, map[string]string{"command": "string", "timeout": "seconds", "background": "boolean"}, []string{"command", "timeout", "background"}, []string{"command"}); err != nil {
			return nil, err
		}
		return out, nil
	}
	execute := func(ctx sdk.Context, params map[string]any) (any, error) {
		command, _ := params["command"].(string)
		requested := 0.0
		hasRequested := false
		if v, ok := params["timeout"]; ok && v != nil {
			if f, ok := v.(float64); ok {
				requested = f
				hasRequested = true
			} else {
				return nil, fmt.Errorf("Invalid timeout %v: give a positive number of seconds (default %v, max %d).", v, timeoutS, maxTimeoutS)
			}
		}
		if hasRequested && (math.IsNaN(requested) || math.IsInf(requested, 0) || requested <= 0) {
			return nil, fmt.Errorf("Invalid timeout %v: give a positive number of seconds (default %v, max %d).", requested, timeoutS, maxTimeoutS)
		}
		timeout := timeoutS
		if hasRequested {
			timeout = requested
		}
		if timeout > maxTimeoutS {
			timeout = maxTimeoutS
		}
		dir := ctx.Cwd()
		if dir == "" {
			dir, _ = os.Getwd()
		}
		if _, err := os.Stat(dir); err != nil {
			return nil, fmt.Errorf("Working directory does not exist: %s", dir)
		}
		snap := budget.snapshot()
		setup := setupCommandRe.MatchString(command)
		budgetNote := ""
		if snap != nil {
			budget.mu.Lock()
			setupSecs, setupFails := budget.setupSeconds, budget.setupFailures
			budget.mu.Unlock()
			if snap.remaining <= 0 {
				return budgetBlocked(fmt.Sprintf("Time budget exhausted (%.0fs of %.0fs used). Stop running commands and write the required output or final answer now.", snap.elapsed, snap.budget), map[string]any{"budgetRemainingSec": 0, "setupSeconds": int(math.Round(setupSecs)), "setupFailures": setupFails}), nil
			}
			cap := snap.remaining - snap.reserve
			if snap.remaining <= snap.reserve {
				cap = math.Max(1, math.Min(5, snap.remaining))
			}
			if timeout > cap {
				timeout = cap
				budgetNote = fmt.Sprintf("[timeout capped to %s by the time budget]", formatSeconds(timeout))
			}
			if setup {
				setupBudget := snap.budget * fractionEnv("SWEET_SETUP_BUDGET_FRACTION", setupBudgetFrac)
				maxFailures := intEnv("SWEET_SETUP_MAX_FAILURES", setupMaxFailures)
				if setupSecs >= setupBudget || setupFails >= maxFailures {
					return budgetBlocked(fmt.Sprintf("Setup budget exhausted (%.0fs of %.0fs used, %d failed/timed-out install or download). Do not start more installs or downloads; use tools already available or a simpler approach, and finish the required output.", setupSecs, setupBudget, setupFails), map[string]any{"budgetRemainingSec": int(math.Round(snap.remaining)), "setupSeconds": int(math.Round(setupSecs)), "setupFailures": setupFails}), nil
				}
			}
		}
		background, _ := params["background"].(bool)
		if background {
			if snap != nil && setup {
				budget.mu.Lock()
				setupSecs, setupFails := budget.setupSeconds, budget.setupFailures
				budget.mu.Unlock()
				return budgetBlocked("Setup commands cannot run in the background while a time budget is active; run this install or download in the foreground so the setup budget applies.", map[string]any{"budgetRemainingSec": int(math.Round(snap.remaining)), "setupSeconds": int(math.Round(setupSecs)), "setupFailures": setupFails}), nil
			}
			startedAt := time.Now()
			bg, err := startShellBackground(command, dir)
			if err != nil {
				return nil, err
			}
			exitCode, finished := backgroundExitCode(bg.statusFile)
			running := !finished
			text := fmt.Sprintf("[background] started pid %d; running detached. log: %s; status: %s. Continue other work, then check once later: cat status_path for the exit code and tail log_path for output. Do not poll with a sleep loop.", bg.pid, bg.logFile, bg.statusFile)
			if !running {
				text = fmt.Sprintf("[background] finished pid %d; exit code %d. log: %s; status: %s.", bg.pid, exitCode, bg.logFile, bg.statusFile)
			}
			details := map[string]any{"background": true, "pid": bg.pid, "running": running, "exitCode": exitCode, "logPath": bg.logFile, "statusPath": bg.statusFile}
			sc := map[string]any{"output": "", "truncated": false, "wall_time_seconds": math.Round(time.Since(startedAt).Seconds()*10) / 10, "background": true, "pid": bg.pid, "log_path": bg.logFile, "status_path": bg.statusFile, "running": running}
			if !running {
				sc["exit_code"] = exitCode
			}
			return sdk.ToolResult{Content: text, Details: details, StructuredContent: sc}, nil
		}
		run := runShell(ctx, command, dir, timeout)
		if snap != nil && setup {
			budget.mu.Lock()
			budget.setupSeconds += run.seconds
			if run.timedOut || run.aborted || run.exitCode != 0 {
				budget.setupFailures++
			} else {
				budget.setupFailures = 0
			}
			budget.mu.Unlock()
		}
		rawOutput := collapseCarriageReturns(run.output)
		fullPath := ""
		truncated := utf8.RuneCountInString(rawOutput) > maxOut
		if truncated {
			fullPath = strings.TrimSuffix(run.outputFile, ".log") + ".full.log"
			if src, err := os.ReadFile(run.outputFile); err == nil {
				_ = os.WriteFile(fullPath, src, 0o644)
			}
		}
		_ = os.Remove(run.outputFile)
		output, _ := truncateMiddle(rawOutput, maxOut, fullPath)
		var notes []string
		if run.aborted {
			notes = append(notes, "[command aborted]")
		} else if run.timedOut {
			if budgetNote != "" {
				notes = append(notes, fmt.Sprintf("[timed out after %s: the time budget capped this command; do not retry with a larger timeout. Use current evidence and write the required output or answer.]", formatSeconds(timeout)))
			} else {
				notes = append(notes, fmt.Sprintf("[timed out after %s: the command was stopped; background jobs it started are still running. If it needs longer, run it again with a larger timeout (seconds), or start it detached with background: true (or nohup CMD > /tmp/NAME.log 2>&1 &) and check status/log once later.]", formatSeconds(timeout)))
			}
		} else if run.exitCode != 0 {
			notes = append(notes, fmt.Sprintf("[exit code %d]", run.exitCode))
		}
		if budgetNote != "" && !run.timedOut {
			notes = append(notes, budgetNote)
		}
		if !run.timedOut && run.seconds >= 30 {
			notes = append(notes, fmt.Sprintf("[took %s]", formatSeconds(run.seconds)))
		}
		body := strings.TrimSpace(output)
		if body == "" {
			body = "(no output)"
		} else {
			body = strings.TrimRight(output, "\n")
		}
		text := body
		if len(notes) > 0 {
			text = body + "\n" + strings.Join(notes, " ")
		}
		details := map[string]any{"exitCode": run.exitCode, "timedOut": run.timedOut, "seconds": run.seconds, "fullOutputPath": fullPath}
		if fullPath == "" {
			details["fullOutputPath"] = nil
		}
		isError := run.aborted || (!run.timedOut && run.exitCode != 0)
		res := sdk.ToolResult{Content: text, Details: details, IsError: isError}
		if !run.aborted {
			sc := map[string]any{"output": rawOutput, "truncated": truncated, "exit_code": run.exitCode, "wall_time_seconds": math.Round(run.seconds*10) / 10}
			if run.timedOut {
				sc["exit_code"] = -1
				sc["timed_out"] = true
			}
			if truncated && fullPath != "" {
				sc["full_output_path"] = fullPath
			}
			res.StructuredContent = sc
		}
		return res, nil
	}
	return sdk.ToolDefinition{
		Name:             "bash",
		Label:            "bash",
		Description:      desc,
		PromptSnippet:    "Run bash commands",
		PromptGuidelines: guidelines,
		Parameters:       schema,
		OutputSchema:     outputSchema,
		PrepareArguments: prepare,
		Execute:          execute,
	}
}

// ---- read ----

func registerReadTool(e *sdk.Extension, cwd string) {
	def, err := sdk.CreateReadToolDefinition(cwd, nil)
	if err != nil {
		return
	}
	def.Description = "Read a text file (up to 2000 lines or 50KB per call; use offset/limit for more) or an image (jpg, png, gif, webp, bmp), which is returned with its path."
	prepare := func(args map[string]any) (map[string]any, error) {
		aliases := map[string]string{"start_line": "offset", "line": "offset", "lines": "limit", "max_lines": "limit"}
		for k, v := range pathAliases {
			aliases[k] = v
		}
		out := aliasArgs(args, aliases)
		if err := requireArgs("read", out, map[string]string{"path": "string", "offset": "first line, 1-based", "limit": "number of lines"}, []string{"path", "offset", "limit"}, []string{"path"}); err != nil {
			return nil, err
		}
		return out, nil
	}
	run := def.Execute
	def.PrepareArguments = prepare
	def.Execute = func(ctx sdk.Context, params map[string]any) (any, error) {
		res, err := run(ctx, params)
		if err != nil {
			return nil, err
		}
		out := toAgentResult(res)
		path, _ := params["path"].(string)
		for i := range out.Content {
			if out.Content[i].Type == "text" && strings.HasPrefix(out.Content[i].Text, "Read image file [") {
				out.Content[i].Text = "Image " + path + " [" + strings.TrimPrefix(out.Content[i].Text, "Read image file [")
			}
		}
		return out, nil
	}
	e.RegisterTool(def.ToolDefinition)
}

func toAgentResult(res any) sdk.AgentToolResult {
	switch v := res.(type) {
	case sdk.AgentToolResult:
		return v
	case *sdk.AgentToolResult:
		if v != nil {
			return *v
		}
	}
	b, err := json.Marshal(res)
	if err != nil {
		return sdk.AgentToolResult{}
	}
	var out sdk.AgentToolResult
	_ = json.Unmarshal(b, &out)
	return out
}

func detailString(res sdk.AgentToolResult, key string) string {
	if res.Details == nil {
		return ""
	}
	b, err := json.Marshal(res.Details)
	if err != nil {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

// ---- edit ----

func lineBigrams(text string) map[string]int {
	normalized := strings.TrimSpace(wsRe.ReplaceAllString(strings.ToLower(text), " "))
	grams := map[string]int{}
	r := []rune(normalized)
	for i := 0; i+1 < len(r); i++ {
		g := string(r[i : i+2])
		if strings.TrimSpace(g) == "" {
			continue
		}
		grams[g]++
	}
	return grams
}

func lineSimilarity(a, b string) float64 {
	if strings.TrimSpace(a) == strings.TrimSpace(b) {
		return 1
	}
	ga, gb := lineBigrams(a), lineBigrams(b)
	overlap, total := 0, 0
	for _, n := range ga {
		total += n
	}
	for _, n := range gb {
		total += n
	}
	for g, n := range ga {
		if m := gb[g]; m < n {
			overlap += m
		} else {
			overlap += n
		}
	}
	if total == 0 {
		return 0
	}
	return float64(2*overlap) / float64(total)
}

func formatLineSnippet(lines []string, first, last, maxLines int) string {
	from := first
	if from < 1 {
		from = 1
	}
	to := last
	if to < from {
		to = from
	}
	if lim := from + maxLines - 1; to > lim {
		to = lim
	}
	if len(lines) < to {
		to = len(lines)
	}
	var out []string
	for ln := from; ln <= to; ln++ {
		text := ""
		if ln-1 < len(lines) {
			text = lines[ln-1]
		}
		if utf8.RuneCountInString(text) > 220 {
			text = string([]rune(text)[:217]) + "..."
		}
		out = append(out, fmt.Sprintf("%4d | %s", ln, text))
	}
	return strings.Join(out, "\n")
}

var editHintRelevant = regexp.MustCompile("Could not find|Found \\d+ occurrences|overlap in|No changes made|must not be empty")

func editFailureHint(cwd, filePath string, edits []any, message string) string {
	if !editHintRelevant.MatchString(message) || len(edits) == 0 {
		return ""
	}
	text, err := os.ReadFile(filepath.Join(cwd, filePath))
	if err != nil {
		text, err = os.ReadFile(filePath)
	}
	if err != nil {
		return ""
	}
	content := strings.ReplaceAll(strings.ReplaceAll(string(text), "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(content, "\n")
	noWrite := "No changes from this edit call were written; earlier tool calls remain."
	editText := func(index int) string {
		if index < 0 || index >= len(edits) {
			return ""
		}
		if m, ok := edits[index].(map[string]any); ok {
			if s, ok := m["oldText"].(string); ok {
				return s
			}
		}
		return ""
	}
	if m := regexp.MustCompile("Could not find edits\\[(\\d+)\\]").FindStringSubmatch(message); m != nil || strings.Contains(message, "Could not find the exact text") {
		index := 0
		if m != nil {
			index, _ = strconv.Atoi(m[1])
		}
		oldText := strings.ReplaceAll(strings.ReplaceAll(editText(index), "\r\n", "\n"), "\r", "\n")
		oldLines := strings.Split(oldText, "\n")
		firstOldLine := -1
		for i, l := range oldLines {
			if strings.TrimSpace(l) != "" {
				firstOldLine = i
				break
			}
		}
		wanted := ""
		if firstOldLine >= 0 {
			wanted = oldLines[firstOldLine]
		}
		if wanted == "" {
			return fmt.Sprintf("\n[edit hint] edits[%d] was not found. Provide a non-empty exact oldText. %s", index, noWrite)
		}
		type scoredLine struct {
			line  int
			score float64
		}
		var scored []scoredLine
		for i, l := range lines {
			if s := lineSimilarity(l, wanted); s >= 0.2 {
				scored = append(scored, scoredLine{i, s})
			}
		}
		if len(scored) == 0 {
			return fmt.Sprintf("\n[edit hint] edits[%d] was not found in %s. Re-read the intended lines with tools.read; oldText must match the current file exactly. %s", index, filePath, noWrite)
		}
		sortScored := func(sl []scoredLine) {
			for i := 1; i < len(sl); i++ {
				for j := i; j > 0 && (sl[j].score > sl[j-1].score || (sl[j].score == sl[j-1].score && sl[j].line < sl[j-1].line)); j-- {
					sl[j], sl[j-1] = sl[j-1], sl[j]
				}
			}
		}
		sortScored(scored)
		best := scored[0]
		var cand []scoredLine
		for _, it := range scored {
			if it.score >= best.score-0.08 && len(cand) < 3 {
				cand = append(cand, it)
			}
		}
		sort.Slice(cand, func(i, j int) bool { return cand[i].line < cand[j].line })
		maxSnippet := len(oldLines)
		if maxSnippet < 1 {
			maxSnippet = 1
		}
		if maxSnippet > 4 {
			maxSnippet = 4
		}
		var blocks []string
		for _, it := range cand {
			first := it.line
			if first < 1 {
				first = 1
			}
			last := it.line + 1 + maxSnippet
			label := fmt.Sprintf("%d%% line match", int(math.Round(it.score*100)))
			if it.score >= 0.999 && lines[it.line] != wanted {
				label = "100% text match; whitespace/case differs"
			}
			blocks = append(blocks, fmt.Sprintf("  line %d (%s):\n%s", it.line+1, label, formatLineSnippet(lines, first, last, 6)))
		}
		readOffset := best.line
		if readOffset < 1 {
			readOffset = 1
		}
		readLimit := len(oldLines) + 4
		if readLimit < 1 {
			readLimit = 1
		}
		if readLimit > 200 {
			readLimit = 200
		}
		return fmt.Sprintf("\n[edit hint] edits[%d] was not found in %s. Closest actual lines (line numbers in the current file):\n%s\nRe-read this range with tools.read({path: %q, offset: %d, limit: %d}) and copy oldText exactly with enough surrounding context. %s", index, filePath, strings.Join(blocks, "\n"), filePath, readOffset, readLimit, noWrite)
	}
	if m := regexp.MustCompile("Found (\\d+) occurrences of edits\\[(\\d+)\\]").FindStringSubmatch(message); m != nil {
		count, _ := strconv.Atoi(m[1])
		index, _ := strconv.Atoi(m[2])
		oldText := editText(index)
		normalized := strings.ReplaceAll(content, "\r\n", "\n")
		wanted := strings.ReplaceAll(strings.ReplaceAll(oldText, "\r\n", "\n"), "\r", "\n")
		var found []int
		if wanted != "" {
			for at := 0; at <= len(normalized); {
				idx := strings.Index(normalized[at:], wanted)
				if idx < 0 {
					break
				}
				pos := at + idx
				found = append(found, strings.Count(normalized[:pos], "\n")+1)
				at = pos + len(wanted)
				if len(wanted) == 0 {
					at++
				}
			}
		}
		var lineList []string
		for i, ln := range found {
			if i >= 6 {
				break
			}
			lineList = append(lineList, fmt.Sprintf("line %d", ln))
		}
		extra := ""
		if len(found) > 6 {
			extra = fmt.Sprintf(", and %d more", len(found)-6)
		} else if len(found) == 0 {
			extra = "locations unavailable"
		}
		var blocks []string
		for i, ln := range found {
			if i >= 3 {
				break
			}
			blocks = append(blocks, fmt.Sprintf("--- line %d ---\n%s", ln, formatLineSnippet(lines, ln-1, ln+1, 3)))
		}
		block := ""
		if len(blocks) > 0 {
			block = "\n" + strings.Join(blocks, "\n")
		}
		listPart := ""
		if len(lineList) > 0 {
			listPart = " (" + strings.Join(lineList, ", ") + extra + ")"
		}
		return fmt.Sprintf("\n[edit hint] edits[%d] matches %d places%s. Add 2-3 surrounding lines that differ around the intended match to make oldText unique.%s\n%s", index, count, listPart, block, noWrite)
	}
	if m := regexp.MustCompile("edits\\[(\\d+)\\] and edits\\[(\\d+)\\] overlap").FindStringSubmatch(message); m != nil {
		return fmt.Sprintf("\n[edit hint] edits[%s] and edits[%s] overlap. Merge them into one edit covering both spans or make the oldText blocks disjoint. %s", m[1], m[2], noWrite)
	}
	return ""
}

func registerEditTool(e *sdk.Extension, cwd string) {
	def, err := sdk.CreateEditToolDefinition(cwd, nil)
	if err != nil {
		return
	}
	def.Description = "Edit one file by exact text replacement. Read the target lines first with tools.read and copy each edits[].oldText exactly from the current file, including indentation and JS/string escaping; it must match exactly once in the original file. Keep edits disjoint and put all changes to one file in a single call. The result shows the changed lines."
	def.Parameters = sdk.Schema{
		"type": "object",
		"properties": map[string]any{
			"path": map[string]any{"type": "string"},
			"edits": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"oldText": map[string]any{"type": "string"},
						"newText": map[string]any{"type": "string"},
					},
					"required": []any{"oldText", "newText"},
				},
			},
		},
		"required": []any{"path", "edits"},
	}
	origPrep := def.PrepareArguments
	oldNew := map[string]string{"old_string": "oldText", "new_string": "newText", "old_str": "oldText", "new_str": "newText", "old": "oldText", "new": "newText"}
	prepare := func(args map[string]any) (map[string]any, error) {
		out := aliasArgs(args, pathAliases)
		out = aliasArgs(out, oldNew)
		if out != nil {
			if list, ok := out["edits"].([]any); ok {
				mapped := make([]any, len(list))
				for i, item := range list {
					if m, ok := item.(map[string]any); ok {
						mapped[i] = aliasArgs(m, oldNew)
					} else {
						mapped[i] = item
					}
				}
				out["edits"] = mapped
			}
		}
		if origPrep != nil {
			if p, err := origPrep(out); err == nil {
				out = p
			}
		}
		if err := requireArgs("edit", out, map[string]string{"path": "string", "edits": "list of {oldText, newText}"}, []string{"path", "edits"}, []string{"path", "edits"}); err != nil {
			return nil, err
		}
		return out, nil
	}
	run := def.Execute
	def.PrepareArguments = prepare
	def.Execute = func(ctx sdk.Context, params map[string]any) (any, error) {
		res, err := run(ctx, params)
		path, _ := params["path"].(string)
		if err != nil {
			var edits []any
			if list, ok := params["edits"].([]any); ok {
				edits = list
			}
			if hint := editFailureHint(cwd, path, edits, err.Error()); hint != "" {
				return nil, errors.New(err.Error() + hint)
			}
			return nil, err
		}
		out := toAgentResult(res)
		diff := detailString(out, "diff")
		snippet := diff
		if utf8.RuneCountInString(diff) > editSnippetChars {
			snippet = string([]rune(diff)[:editSnippetChars]) + "\n[... diff cut; read the file to see the rest]"
		}
		if snippet != "" {
			snippet = "\n" + snippet
		}
		n := 1
		if list, ok := params["edits"].([]any); ok {
			n = len(list)
		}
		plural := "s"
		if n == 1 {
			plural = ""
		}
		out.Content = []sdk.ToolResultContent{{Type: "text", Text: fmt.Sprintf("Edited %s (%d replacement%s). Changed lines (- old, + new):%s", path, n, plural, snippet)}}
		return out, nil
	}
	e.RegisterTool(def.ToolDefinition)
}

// ---- write ----

func registerWriteTool(e *sdk.Extension, cwd string) {
	def, err := sdk.CreateWriteToolDefinition(cwd, nil)
	if err != nil {
		return
	}
	prepare := func(args map[string]any) (map[string]any, error) {
		aliases := map[string]string{"contents": "content", "text": "content", "data": "content"}
		for k, v := range pathAliases {
			aliases[k] = v
		}
		out := aliasArgs(args, aliases)
		if err := requireArgs("write", out, map[string]string{"path": "string", "content": "string"}, []string{"path", "content"}, []string{"path", "content"}); err != nil {
			return nil, err
		}
		return out, nil
	}
	run := def.Execute
	def.PrepareArguments = prepare
	def.Execute = func(ctx sdk.Context, params map[string]any) (any, error) {
		res, err := run(ctx, params)
		if err != nil {
			return nil, err
		}
		out := toAgentResult(res)
		path, _ := params["path"].(string)
		content, _ := params["content"].(string)
		lines := countLines(content)
		plural := "s"
		if lines == 1 {
			plural = ""
		}
		out.Content = []sdk.ToolResultContent{{Type: "text", Text: fmt.Sprintf("Wrote %s (%d line%s, %d bytes).", path, lines, plural, len(content))}}
		return out, nil
	}
	e.RegisterTool(def.ToolDefinition)
}
