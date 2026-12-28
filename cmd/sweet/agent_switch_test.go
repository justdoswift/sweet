package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

type switchTestEnv struct {
	root       string
	home       string
	sharedDir  string
	harnessDir string
	logPath    string
	sweetPi    string
}

const fakeRuntimePiSrc = `#!/usr/bin/env python3
import os, sys, json
args = sys.argv[1:]
log = os.environ.get("FAKE_PI_LOG", "")
entry = {
    "exe": sys.argv[0],
    "argv": args,
    "SWEET_HARNESS_DIR": os.environ.get("SWEET_HARNESS_DIR", ""),
    "GOTOOLCHAIN": os.environ.get("GOTOOLCHAIN", ""),
}
if log:
    with open(log, "a", encoding="utf-8") as f:
        f.write(json.dumps(entry) + "\n")
session = ""
for i, a in enumerate(args):
    if a == "--session" and i + 1 < len(args):
        session = args[i + 1]
    elif a.startswith("--session="):
        session = a.split("=", 1)[1]
for line in sys.stdin:
    try:
        cmd = json.loads(line)
    except Exception:
        continue
    kind = cmd.get("type")
    out = None
    if kind == "get_state":
        sid = "fake-session"
        if session:
            try:
                with open(session, encoding="utf-8") as f:
                    for ln in f:
                        try:
                            obj = json.loads(ln)
                        except Exception:
                            continue
                        if obj.get("type") == "session" and obj.get("id"):
                            sid = obj["id"]
                            break
            except Exception:
                pass
        out = {"type": "response", "id": cmd.get("id"), "command": "get_state", "success": True,
               "data": {"model": {"id": "m", "name": "M", "provider": "p", "contextWindow": 128000},
                        "thinkingLevel": "off", "sessionFile": session, "sessionId": sid}}
    elif kind == "get_commands":
        out = {"type": "response", "id": cmd.get("id"), "command": "get_commands", "success": True,
               "data": {"commands": []}}
    elif kind == "get_messages":
        out = {"type": "response", "id": cmd.get("id"), "command": "get_messages", "success": True,
               "data": {"messages": []}}
    elif kind == "get_tree":
        out = {"type": "response", "id": cmd.get("id"), "command": "get_tree", "success": True,
               "data": {"leafId": None, "tree": []}}
    if out is not None:
        print(json.dumps(out), flush=True)
`

func writeFakeRuntime(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(fakeRuntimePiSrc), 0o755); err != nil {
		t.Fatal(err)
	}
}

func setupSwitchTestEnv(t *testing.T) switchTestEnv {
	t.Helper()
	root := t.TempDir()
	env := switchTestEnv{
		root:       root,
		home:       filepath.Join(root, "home"),
		sharedDir:  filepath.Join(root, "shared-sessions"),
		harnessDir: filepath.Join(root, "harness"),
		logPath:    filepath.Join(root, "fake-pi.log"),
		sweetPi:    filepath.Join(root, "bin", "fake-sweet-pi"),
	}
	for _, dir := range []string{env.home, env.sharedDir, env.harnessDir, filepath.Dir(env.sweetPi)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFakeRuntime(t, env.sweetPi)
	writeFakeRuntime(t, filepath.Join(env.home, ".local", "share", "sweet-go", "bin", "sweet-go"))
	writeFakeRuntime(t, filepath.Join(env.home, ".local", "share", "sweet-pig", "bin", "pig-sweet"))
	writeFakeRuntime(t, filepath.Join(env.home, ".local", "share", "sweet-bolt", "pi-bolt", "pi"))

	t.Setenv("HOME", env.home)
	t.Setenv("SWEET_INSTALL_ROOT", filepath.Join(root, "sweet-install"))
	t.Setenv("SWEET_SHARED_SESSIONS_DIR", env.sharedDir)
	t.Setenv("SWEET_HARNESS_DIR", env.harnessDir)
	t.Setenv("SWEET_PI", env.sweetPi)
	t.Setenv("SWEET_GO_HOME", "")
	t.Setenv("SWEET_PIG_HOME", "")
	t.Setenv("SWEET_BOLT_HOME", "")
	t.Setenv("FAKE_PI_LOG", env.logPath)
	t.Setenv("GEXI_SOCKET", "")
	t.Setenv("GEXI_PANE", "")
	oldOverride := currentAgentOverride
	currentAgentOverride = ""
	t.Cleanup(func() { currentAgentOverride = oldOverride })
	return env
}

func writeTestSession(t *testing.T, dir, id string, lines ...string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "2026-12-26T00-00-00-000Z_"+id+".jsonl")
	all := append([]string{
		`{"type":"session","version":3,"id":"` + id + `","timestamp":"2026-12-26T00:00:00.000Z","cwd":"/tmp"}`,
	}, lines...)
	if err := os.WriteFile(path, []byte(strings.Join(all, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readFakeLog(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		out = append(out, m)
	}
	return out
}

func lastLogFor(t *testing.T, logPath, exeSuffix string) map[string]any {
	t.Helper()
	var found map[string]any
	for _, m := range readFakeLog(t, logPath) {
		if exe, _ := m["exe"].(string); strings.HasSuffix(exe, exeSuffix) {
			found = m
		}
	}
	if found == nil {
		t.Fatalf("no fake log entry for %s", exeSuffix)
	}
	return found
}

func argvStrings(m map[string]any) []string {
	raw, _ := m["argv"].([]any)
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		s, _ := v.(string)
		out = append(out, s)
	}
	return out
}

func TestEnsureSharedSessionCopiesAndReusesLongerCopy(t *testing.T) {
	env := setupSwitchTestEnv(t)
	srcDir := filepath.Join(env.root, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	orig := writeTestSession(t, srcDir, "sync-a", `{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-26T00:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"KEEP-ME"}]}}`)
	shared, err := ensureSharedSession(orig, "sync-a")
	if err != nil {
		t.Fatal(err)
	}
	if !inSharedSessions(shared) {
		t.Fatalf("shared path %q not under %q", shared, env.sharedDir)
	}
	data, err := os.ReadFile(shared)
	if err != nil || !strings.Contains(string(data), "KEEP-ME") {
		t.Fatalf("shared session = %q, err=%v", data, err)
	}
	// Appending messages in the shared file is the source of truth; a stale,
	// shorter runtime snapshot must not overwrite it on a later switch.
	if err := os.WriteFile(shared, append(data, []byte(`{"type":"message","id":"u2","parentId":"u1","timestamp":"2026-12-26T00:00:02.000Z","message":{"role":"user","content":[{"type":"text","text":"NEWER-SHARED"}]}}
`)...), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := ensureSharedSession(orig, "sync-a")
	if err != nil || again != shared {
		t.Fatalf("ensureSharedSession again = %q, %v", again, err)
	}
	got, _ := os.ReadFile(again)
	if !strings.Contains(string(got), "NEWER-SHARED") {
		t.Fatalf("longer shared copy was overwritten: %s", got)
	}
}

func TestSwitchAgentKeepsMessagesInSharedSession(t *testing.T) {
	env := setupSwitchTestEnv(t)
	origDir := filepath.Join(env.root, "pi-sessions")
	if err := os.MkdirAll(origDir, 0o755); err != nil {
		t.Fatal(err)
	}
	orig := writeTestSession(t, origDir, "sync-test",
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-26T00:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"KEEP-ME"}]}}`,
		`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-12-26T00:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"ASSIST-ME"}],"stopReason":"stop"}}`,
	)
	oldClient, err := sweet.Start(sweet.Config{
		Pi: env.sweetPi, Args: []string{"--session", orig}, Dir: env.root, Env: os.Environ(),
	})
	if err != nil {
		t.Fatal(err)
	}
	u := &tui{
		client: oldClient, sessionFile: orig, sessionID: "sync-test",
		agentName: "sweet", responses: make(chan cmdResult, 4),
		model: "pi", toolStarts: map[string]time.Time{},
	}
	if !u.switchAgent("sweet-go") {
		t.Fatalf("switch to sweet-go failed: %+v", u.items)
	}
	if u.agentName != "sweet-go" {
		t.Fatalf("agent name = %q, want sweet-go", u.agentName)
	}
	sharedFile := u.sessionFile
	if !inSharedSessions(sharedFile) {
		t.Fatalf("session file %q not in shared area", sharedFile)
	}
	goLog := lastLogFor(t, env.logPath, filepath.Join("sweet-go", "bin", "sweet-go"))
	goArgv := argvStrings(goLog)
	if !containsPair(goArgv, "--session", sharedFile) {
		t.Fatalf("sweet-go argv = %v, want --session %s", goArgv, sharedFile)
	}
	if containsString(goArgv, "-e") {
		t.Fatalf("sweet-go argv should not load harness args: %v", goArgv)
	}
	if h, _ := goLog["SWEET_HARNESS_DIR"].(string); h != "" {
		t.Fatalf("sweet-go SWEET_HARNESS_DIR = %q, want empty", h)
	}

	if !u.switchAgent("sweet-bolt") {
		t.Fatalf("switch to sweet-bolt failed: %+v", u.items)
	}
	if !inSharedSessions(sharedFile) {
		t.Fatalf("session file %q not in shared area", sharedFile)
	}
	if u.agentName != "sweet-bolt" || sweetAgentName() != "sweet-bolt" {
		t.Fatalf("agent name = %q / override %q", u.agentName, sweetAgentName())
	}
	got, err := os.ReadFile(sharedFile)
	if err != nil || !strings.Contains(string(got), "KEEP-ME") || !strings.Contains(string(got), "ASSIST-ME") {
		t.Fatalf("shared session lost messages: %q err=%v", got, err)
	}
	boltLog := lastLogFor(t, env.logPath, filepath.Join("sweet-bolt", "pi-bolt", "pi"))
	argv := argvStrings(boltLog)
	if !containsPair(argv, "--session", sharedFile) {
		t.Fatalf("sweet-bolt argv = %v, want --session %s", argv, sharedFile)
	}
	if h, _ := boltLog["SWEET_HARNESS_DIR"].(string); h != filepath.Join(env.home, ".local", "share", "sweet-bolt", "harness") {
		t.Fatalf("sweet-bolt SWEET_HARNESS_DIR = %q", h)
	}
	if _, err := os.Stat(filepath.Join(env.home, ".local", "share", "sweet-bolt", "harness", "extensions")); err != nil {
		t.Fatalf("sweet-bolt harness not installed in its dir: %v", err)
	}

	// Simulate a new message written by sweet-bolt, then switch to sweet-pig.
	extra := `{"type":"message","id":"u2","parentId":"a1","timestamp":"2026-12-26T00:00:03.000Z","message":{"role":"user","content":[{"type":"text","text":"BOLT-ADDED"}]}}` + "\n"
	f, err := os.OpenFile(sharedFile, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(extra); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	if !u.switchAgent("sweet-pig") {
		t.Fatalf("switch to sweet-pig failed: %+v", u.items)
	}
	if u.sessionFile != sharedFile {
		t.Fatalf("second switch moved session to %q, want same shared file %q", u.sessionFile, sharedFile)
	}
	pigLog := lastLogFor(t, env.logPath, filepath.Join("sweet-pig", "bin", "pig-sweet"))
	pigArgv := argvStrings(pigLog)
	if !containsPair(pigArgv, "--session", sharedFile) {
		t.Fatalf("sweet-pig argv = %v, want --session %s", pigArgv, sharedFile)
	}
	if containsString(pigArgv, "-e") {
		t.Fatalf("sweet-pig argv should not load harness args: %v", pigArgv)
	}
	if g, _ := pigLog["GOTOOLCHAIN"].(string); g != "auto" {
		t.Fatalf("sweet-pig GOTOOLCHAIN = %q, want auto", g)
	}
	got, _ = os.ReadFile(sharedFile)
	if !strings.Contains(string(got), "KEEP-ME") || !strings.Contains(string(got), "BOLT-ADDED") {
		t.Fatalf("shared session lost cross-runtime messages: %q", got)
	}

	if !u.switchAgent("sweet") {
		t.Fatalf("switch back to sweet failed: %+v", u.items)
	}
	if u.sessionFile != sharedFile || u.agentName != "sweet" {
		t.Fatalf("switch back = file %q agent %q", u.sessionFile, u.agentName)
	}
	sweetLog := lastLogFor(t, env.logPath, "fake-sweet-pi")
	sweetArgv := argvStrings(sweetLog)
	if !containsPair(sweetArgv, "--session", sharedFile) {
		t.Fatalf("sweet argv = %v, want shared --session %s", sweetArgv, sharedFile)
	}
	if !containsString(sweetArgv, "-e") {
		t.Fatalf("sweet argv should load harness extensions: %v", sweetArgv)
	}
	got, _ = os.ReadFile(sharedFile)
	if !strings.Contains(string(got), "BOLT-ADDED") {
		t.Fatalf("switching back lost messages: %q", got)
	}
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func containsPair(list []string, key, value string) bool {
	for i := 0; i+1 < len(list); i++ {
		if list[i] == key && list[i+1] == value {
			return true
		}
	}
	return false
}

func TestSwitchAgentMissingRuntimeKeepsCurrentClient(t *testing.T) {
	env := setupSwitchTestEnv(t)
	if err := os.Remove(filepath.Join(env.home, ".local", "share", "sweet-go", "bin", "sweet-go")); err != nil {
		t.Fatal(err)
	}
	orig := writeTestSession(t, filepath.Join(env.root, "src"), "keep-run",
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-26T00:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"KEEP-RUN"}]}}`)
	client, err := sweet.Start(sweet.Config{Pi: env.sweetPi, Args: []string{"--session", orig}, Dir: env.root, Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	u := &tui{client: client, sessionFile: orig, sessionID: "keep-run", agentName: "sweet", responses: make(chan cmdResult, 4)}
	if u.switchAgent("sweet-go") {
		t.Fatal("switch succeeded without a sweet-go runtime")
	}
	if u.client != client || u.agentName != "sweet" || u.sessionFile != orig {
		t.Fatalf("failed switch disturbed state: client changed=%v agent=%q file=%q", u.client != client, u.agentName, u.sessionFile)
	}
	select {
	case <-client.Done():
		t.Fatal("failed switch closed the working runtime")
	default:
	}
	if note := lastNote(u); !strings.Contains(note, "切换失败") {
		t.Fatalf("note = %q", note)
	}
	_ = client.Close()
}

func TestSwitchAgentRuntimeExitRollsBack(t *testing.T) {
	env := setupSwitchTestEnv(t)
	orig := writeTestSession(t, filepath.Join(env.root, "src"), "rollback",
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-26T00:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"KEEP"}]}}`)
	client, err := sweet.Start(sweet.Config{Pi: env.sweetPi, Args: []string{"--session", orig}, Dir: env.root, Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	u := &tui{client: client, sessionFile: orig, sessionID: "rollback", agentName: "sweet", responses: make(chan cmdResult, 4), model: "m"}
	bail := filepath.Join(env.home, ".local", "share", "sweet-go", "bin", "sweet-go")
	if err := os.WriteFile(bail, []byte("#!/bin/sh\necho 'boom: runtime failed to start' >&2\nsleep 0.1\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if u.switchAgent("sweet-go") {
		t.Fatal("switch succeeded although the new runtime exited during startup")
	}
	if u.agentName != "sweet" {
		t.Fatalf("agentName after failed switch = %q, want sweet", u.agentName)
	}
	if note := lastNote(u); !strings.Contains(note, "切换失败") || !strings.Contains(note, "boom") {
		t.Fatalf("note = %q, want failure with runtime stderr", note)
	}
	if u.client == nil {
		t.Fatal("no runtime left after rollback")
	}
	defer u.client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	resp, err := u.client.Call(ctx, map[string]any{"type": "get_state"})
	cancel()
	if err != nil || !resp.Success {
		t.Fatalf("rollback runtime did not answer get_state: err=%v success=%v", err, resp.Success)
	}
}

func TestStartAgentSwitchIsAsyncAndIgnoresCtrlC(t *testing.T) {
	env := setupSwitchTestEnv(t)
	orig := writeTestSession(t, filepath.Join(env.root, "src"), "async-switch",
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-12-26T00:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"KEEP-ASYNC"}]}}`)
	client, err := sweet.Start(sweet.Config{Pi: env.sweetPi, Args: []string{"--session", orig}, Dir: env.root, Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	// Delay sweet-go's first response so we can act while the switch is in flight.
	slow := strings.Replace(fakeRuntimePiSrc, "for line in sys.stdin:", "import time\ntime.sleep(0.4)\nfor line in sys.stdin:", 1)
	goPath := filepath.Join(env.home, ".local", "share", "sweet-go", "bin", "sweet-go")
	if err := os.WriteFile(goPath, []byte(slow), 0o755); err != nil {
		t.Fatal(err)
	}
	u := &tui{client: client, sessionFile: orig, sessionID: "async-switch", agentName: "sweet", responses: make(chan cmdResult, 4), model: "m"}
	u.startAgentSwitch("sweet-go")
	if u.agentSwitching != "sweet-go" {
		t.Fatalf("agentSwitching = %q, want sweet-go", u.agentSwitching)
	}
	if got := u.status(); !strings.Contains(got, "正在切换到 sweet-go") {
		t.Fatalf("status = %q, want switching status", got)
	}
	u.onKey(keyEvent{kind: keyCtrlC})
	if u.quit {
		t.Fatal("Ctrl+C during agent switch quit the TUI")
	}
	select {
	case <-client.Done():
		t.Fatal("old runtime was closed before the new runtime was ready")
	default:
	}
	select {
	case res := <-u.agentSwitchDone:
		u.finishAgentSwitch(res)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for async switch")
	}
	if u.agentName != "sweet-go" || u.agentSwitching != "" || u.statusOverride != "" {
		t.Fatalf("after switch agent=%q switching=%q status=%q", u.agentName, u.agentSwitching, u.statusOverride)
	}
	if note := lastNote(u); !strings.Contains(note, "已切换到 sweet-go") {
		t.Fatalf("note = %q", note)
	}
	data, err := os.ReadFile(u.sessionFile)
	if err != nil || !strings.Contains(string(data), "KEEP-ASYNC") {
		t.Fatalf("shared session missing message: %q err=%v", data, err)
	}
	_ = u.client.Close()
}

func TestAgentSwitchCommandAndPicker(t *testing.T) {
	u := &tui{slashCmds: append([]slashCommand(nil), builtinSlashCommands...), agentName: "sweet-bolt"}
	found := false
	for _, c := range u.slashCommandList() {
		if c.Name == "agent-switch" {
			found = true
		}
	}
	if !found {
		t.Fatal("agent-switch missing from palette")
	}
	u.runAgentSwitchSlash("")
	if !u.agentPicker.open {
		t.Fatal("picker did not open")
	}
	if u.agentPicker.cursor != 2 {
		t.Fatalf("cursor = %d, want sweet-bolt index 2", u.agentPicker.cursor)
	}
	panel := strings.Join(lineTexts(u.agentPickerLines(80)), "\n")
	for _, want := range []string{"切换 Agent", "sweet", "sweet-go", "sweet-bolt", "sweet-pig", "当前"} {
		if !strings.Contains(panel, want) {
			t.Fatalf("picker panel missing %q:\n%s", want, panel)
		}
	}
	u.onAgentPickerKey(keyEvent{kind: keyEsc})
	if u.agentPicker.open {
		t.Fatal("Esc did not close the agent picker")
	}
}

func TestBottomBorderOmitsAgentName(t *testing.T) {
	u := &tui{width: 100, height: 24, model: "m", agentName: "sweet-bolt", contextWindow: 128000, contextTokens: 32000, contextKnown: true}
	rows := boxRows(u.frame())
	bottom := strings.TrimLeft(rows[u.height], " ")
	if strings.Contains(bottom, "sweet-bolt") || !strings.Contains(bottom, "25% · --") {
		t.Fatalf("bottom border = %q, want context status without the agent badge", bottom)
	}
	if !strings.HasPrefix(bottom, "╰") || !strings.HasSuffix(bottom, "─╯") {
		t.Fatalf("bottom border = %q", bottom)
	}
}

func lineTexts(lines []sweet.Line) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		var b strings.Builder
		for _, s := range l {
			b.WriteString(s.Text)
		}
		out = append(out, b.String())
	}
	return out
}
