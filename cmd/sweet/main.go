// Command sweet is gexi's own coding agent: a small terminal front end over
// Pi's RPC mode. Pi runs the agent; sweet talks to it as `pi --mode rpc`.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/justdoswift/sweet/sweet"
)

// launchDir is the --cwd flag Sweet was started with, kept so an in-process
// /agent-switch launches the next runtime in the same working directory.
var launchDir string

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "update", "upgrade":
			os.Exit(runUpdate(os.Args[2:]))
		}
	}
	fs := flag.NewFlagSet("sweet", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	version := fs.Bool("version", false, "print the version")
	cont := fs.Bool("continue", false, "resume the newest conversation in this folder")
	contShort := fs.Bool("c", false, "resume the newest conversation in this folder")
	session := fs.String("session", "", "resume the session with this path or id")
	noSession := fs.Bool("no-session", false, "do not save the conversation")
	model := fs.String("model", "", "model pattern passed to pi")
	provider := fs.String("provider", "", "provider passed to pi")
	piPath := fs.String("pi", "", "pi executable (default: SWEET_PI, the pi next to sweet, then PATH)")
	dir := fs.String("cwd", "", "working directory")
	noHarness := fs.Bool("no-harness", false, "start pi without the sweet harness extensions")
	prebuildBolt := fs.Bool("prebuild-bolt", false, "internal: rebuild the sweet-bolt precompiled binary")
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *prebuildBolt {
		if err := sweet.PrebuildSweetBolt(); err != nil {
			fmt.Fprintln(os.Stderr, "sweet:", err)
			os.Exit(1)
		}
		return
	}
	launchDir = *dir
	if *version {
		fmt.Println("sweet " + sweet.Version)
		return
	}

	pi := *piPath
	if pi == "" {
		pi = resolvePi()
	}
	boltPi := sweet.IsSweetBoltPiPath(pi)
	var piArgs []string
	if !*noHarness {
		if boltPi {
			piArgs = append(piArgs, sweet.HarnessArgsAt(sweet.SweetBoltHarnessDirForPi(pi))...)
		} else {
			piArgs = append(piArgs, sweet.HarnessArgs()...)
		}
	}
	if *cont || *contShort {
		piArgs = append(piArgs, "--continue")
	}
	if *session != "" {
		piArgs = append(piArgs, "--session", *session)
	}
	if *noSession {
		piArgs = append(piArgs, "--no-session")
	}
	if *model != "" {
		piArgs = append(piArgs, "--model", *model)
	}
	if *provider != "" {
		piArgs = append(piArgs, "--provider", *provider)
	}
	if boltPi && !*noHarness {
		sweet.MaybeStartSweetBoltPrebuild(pi)
		pi = sweet.ResolveSweetBoltPi(pi)
	}
	env := withEnv(withoutGexiEventsEnv(os.Environ()), "SWEET_VERSION", sweet.Version)
	if agentDir, err := sweet.AgentDir(); err == nil && agentDir != "" {
		_ = sweet.SeedAgentDir(agentDir)
		env = withEnv(env, "PI_CODING_AGENT_DIR", agentDir)
	}
	client, err := sweet.Start(sweet.Config{
		Pi: pi, Args: piArgs, Dir: *dir, Env: env,
		KeepRawStream: os.Getenv("SWEET_TRACE_STREAM") == "full",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "sweet:", err)
		os.Exit(1)
	}

	code := 0
	if prompt := strings.TrimSpace(strings.Join(fs.Args(), " ")); prompt != "" {
		code = runOnce(client, prompt)
	} else {
		code = runREPL(client)
		if req := pendingReload; req != nil {
			pendingReload = nil
			_ = client.Close()
			// /reload is the one moment a resumed session refreshes the
			// prompt sections frozen for cache stability (AGENTS.md, skills, docs).
			if err := syscall.Exec(req.Path, req.Args, withEnv(os.Environ(), "SWEET_PROMPT_REFRESH", "1")); err != nil {
				fmt.Fprintln(os.Stderr, "sweet: reload:", err)
				code = 1
			}
			os.Exit(code)
		}
		printResumeHint(client)
	}
	_ = client.Close()
	os.Exit(code)
}

func withEnv(env []string, key, value string) []string {
	return append(withoutEnv(env, key), key+"="+value)
}

func withoutEnv(env []string, key string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// printResumeHint prints how to come back to this conversation after Sweet
// quits, as Pi does when its own interactive UI exits.
func printResumeHint(client *sweet.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	resp, err := client.Call(ctx, map[string]any{"type": "get_state"})
	if err != nil || !resp.Success {
		return
	}
	var state struct {
		SessionFile string `json:"sessionFile"`
		SessionID   string `json:"sessionId"`
	}
	if json.Unmarshal(resp.Data, &state) != nil {
		return
	}
	// Prefer the session file path: /agent-switch keeps shared sessions in
	// the common area outside any runtime's own store, and every runtime
	// opens an absolute --session path.
	arg := strings.TrimSpace(state.SessionFile)
	if arg == "" {
		arg = strings.TrimSpace(state.SessionID)
	}
	if arg == "" {
		return
	}
	fmt.Printf("\nTo resume this session:\n%s --session %s\n", resumeLauncher(), shellArg(arg))
}

// resumeLauncher is the command that reopens this session on the runtime it
// is actually running on, so a copied hint keeps sweet-pig/sweet-go/sweet-bolt/
// sweet-blood sessions on their own launcher.
func resumeLauncher() string {
	switch sweetAgentName() {
	case "sweet-pig":
		return "sweet-pig"
	case "sweet-go":
		return "sweet-go"
	case "sweet-bolt":
		return "sweet-bolt"
	case "sweet-blood":
		return "sweet-blood"
	}
	return "sweet"
}

func shellArg(s string) string {
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' || r == '/' || r == ':' || r == '@' || r == '+' || r == '~') {
			return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
		}
	}
	return s
}

// resolvePi picks the pi to run: SWEET_PI when set, the pi that sits beside
// the real sweet executable (including through the ~/.local/bin symlink),
// and the pi on PATH otherwise.
func resolvePi() string {
	if v := os.Getenv("SWEET_PI"); v != "" {
		return v
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		if p := piBeside(filepath.Dir(exe)); p != "" {
			return p
		}
	}
	return "pi"
}

// piBeside is an executable pi in dir, or "".
func piBeside(dir string) string {
	candidate := filepath.Join(dir, "pi")
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
		return candidate
	}
	return ""
}

// turnState is what the printer remembers across the events of one run: a
// streamed line with no newline yet, so the next block starts on its own.
type turnState struct {
	mid   bool
	trace *sessionTrace
}

func (s *turnState) newline() {
	if s.mid {
		fmt.Println()
		s.mid = false
	}
}

// handleEvent prints one record from Pi and reports whether the run has
// settled, which is when Pi will not continue on its own.
func handleEvent(client *sweet.Client, ev sweet.Record, s *turnState) bool {
	s.trace.event(ev)
	switch ev.Type {
	case "message_update":
		if a := ev.AssistantMessageEvent; a != nil && a.Type == "text_delta" && a.Delta != "" {
			fmt.Print(a.Delta)
			s.mid = !strings.HasSuffix(a.Delta, "\n")
		}
	case "message_end":
		var msg struct {
			Role         string `json:"role"`
			StopReason   string `json:"stopReason"`
			ErrorMessage string `json:"errorMessage"`
		}
		_ = json.Unmarshal(ev.Message, &msg)
		if msg.Role == "assistant" {
			s.newline()
			if msg.StopReason == "error" && msg.ErrorMessage != "" {
				fmt.Fprintln(os.Stderr, "sweet:", msg.ErrorMessage)
			}
		}
	case "tool_execution_start":
		if ev.EffectiveParentToolCallID() != "" {
			break
		}
		s.newline()
		args := briefArgs(ev.Args)
		if ev.ToolName == "subagent" {
			var call toolCall
			startSubagentCall(&call, ev.Args)
			args = call.args
		}
		fmt.Printf("⏺ %s %s\n", ev.ToolName, args)
	case "tool_execution_end":
		if ev.IsError && ev.EffectiveParentToolCallID() == "" {
			s.newline()
			fmt.Printf("  ✗ %s\n", ev.ToolName)
		}
	case "extension_ui_request":
		handleExtensionUI(client, ev, s)
	case "agent_settled":
		s.newline()
		return true
	}
	return false
}

// handleExtensionUI prints what an extension wants and answers its dialogs.
// Sweet has no dialogs of its own, so every blocking request is
// cancelled rather than left hanging.
func handleExtensionUI(client *sweet.Client, ev sweet.Record, s *turnState) {
	switch ev.Method {
	case "notify":
		if text := ev.UIText(); text != "" {
			s.newline()
			fmt.Printf("· %s\n", text)
		}
	case "select", "confirm", "input", "editor":
		s.newline()
		title := ev.Title
		if msg := ev.UIText(); msg != "" {
			title = strings.TrimSpace(title + ": " + msg)
		}
		if title == "" {
			title = ev.Method
		}
		fmt.Printf("? %s (cancelled: no dialog in sweet %s yet)\n", title, sweet.Version)
		_ = client.AnswerExtension(ev.ID, map[string]any{"cancelled": true})
	}
}

// briefArgs is a tool call's arguments on one short line.
func briefArgs(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return ""
	}
	if v, ok := args["agent"].(string); ok && v != "" {
		if task, ok := args["task"].(string); ok && task != "" {
			return truncate(oneLine(v+": "+task), 100)
		}
		return truncate(oneLine(v), 100)
	}
	for _, key := range []string{"command", "path", "file_path", "pattern", "query", "url"} {
		if v, ok := args[key].(string); ok && v != "" {
			return truncate(oneLine(v), 100)
		}
	}
	if code, ok := args["code"].(string); ok && code != "" {
		return truncate(oneLine(codemodeHint(code)), 100)
	}
	data, _ := json.Marshal(args)
	return truncate(oneLine(string(data)), 100)
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// runOnce sends one prompt, streams the answer, and returns when the run
// settles.
// promptWaitTimeout bounds how long a prompt/steer RPC may take to answer.
// The agent can think for a while before Pi acknowledges it, so follow the
// configured task budget plus a small grace; tests and interactive use
// without a budget get two minutes instead of a hard 30 seconds.
func promptWaitTimeout() time.Duration {
	const fallback = 2 * time.Minute
	const grace = 15 * time.Second
	if raw := strings.TrimSpace(os.Getenv("SWEET_TIME_BUDGET_SEC")); raw != "" {
		if sec, err := strconv.ParseFloat(raw, 64); err == nil && sec > 0 {
			return time.Duration(sec*float64(time.Second)) + grace
		}
	}
	return fallback
}

func runOnce(client *sweet.Client, prompt string) int {
	ctx, cancel := context.WithTimeout(context.Background(), promptWaitTimeout())
	resp, err := client.Prompt(ctx, prompt)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "sweet:", err)
		return 1
	}
	if !resp.Success {
		fmt.Fprintln(os.Stderr, "sweet:", responseError(resp))
		return 1
	}
	s := &turnState{trace: newSessionTrace("once")}
	defer s.trace.close()
	s.trace.note("user_prompt", map[string]any{"text": prompt, "images": 0})
	for {
		select {
		case ev := <-client.Events():
			if handleEvent(client, ev, s) {
				return 0
			}
		case <-client.Done():
			fmt.Fprintln(os.Stderr, "sweet: pi exited")
			return 1
		}
	}
}

func responseError(resp sweet.Record) string {
	if resp.Error != "" {
		return resp.Error
	}
	return "pi rejected the command"
}

// runREPL picks the interactive front end: the Amp-style terminal UI on a
// terminal, and a plain line loop when input is piped.
func runREPL(client *sweet.Client) int {
	if term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		return runTUI(client)
	}
	return runPlainREPL(client)
}

// runPlainREPL is the line loop for piped input: one line is a prompt,
// another line while the agent works steers it.
func runPlainREPL(client *sweet.Client) int {
	fmt.Printf("sweet %s\n", sweet.Version)
	lines := make(chan string)
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)

	s := &turnState{trace: newSessionTrace("repl")}
	defer s.trace.close()
	busy := false
	prompt := func() { fmt.Print("› ") }
	prompt()

	for {
		select {
		case line, ok := <-lines:
			if !ok {
				// End of input: leave at once when idle, and let a run in
				// flight finish printing when one is going.
				if !busy {
					return 0
				}
				lines = nil
				continue
			}
			text := strings.TrimSpace(line)
			if text == "" {
				prompt()
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), promptWaitTimeout())
			resp, err := client.PromptWithBehavior(ctx, text, "steer")
			cancel()
			if err != nil {
				fmt.Fprintln(os.Stderr, "sweet:", err)
				prompt()
				continue
			}
			if !resp.Success {
				fmt.Fprintln(os.Stderr, "sweet:", responseError(resp))
				prompt()
				continue
			}
			wasBusy := busy
			var data struct {
				Disposition string `json:"disposition"`
			}
			_ = json.Unmarshal(resp.Data, &data)
			if wasBusy {
				s.trace.note("user_steer", map[string]any{"text": text})
			} else {
				s.trace.note("user_prompt", map[string]any{"text": text, "images": 0})
			}
			if data.Disposition == "handled" && !wasBusy {
				s.trace.note("user_handled", map[string]any{"text": text})
				prompt()
				continue
			}
			busy = true
		case ev := <-client.Events():
			if handleEvent(client, ev, s) {
				busy = false
				if lines == nil {
					return 0
				}
				prompt()
			}
		case <-sig:
			if !busy {
				return 0
			}
			fmt.Println("\n(aborting)")
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_, _ = client.Abort(ctx)
			}()
		case <-client.Done():
			fmt.Fprintln(os.Stderr, "sweet: pi exited")
			return 1
		}
	}
}
