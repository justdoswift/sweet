package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

// agentChoice is one runtime the TUI can switch to with /agent-switch. All
// four speak the same Pi RPC protocol and share the same JSONL session format,
// so the conversation can move between them without restarting Sweet.
type agentChoice struct {
	Name        string
	Description string
}

var agentChoices = []agentChoice{
	{Name: "sweet", Description: "默认 Pi 运行时"},
	{Name: "sweet-go", Description: "Go 运行时"},
	{Name: "sweet-bolt", Description: "Pi-Bolt 运行时"},
	{Name: "sweet-pig", Description: "PiG 运行时"},
}

// agentPicker is the /agent-switch chooser drawn above the input box.
type agentPicker struct {
	open   bool
	cursor int

	hitRel map[int]int
	hits   map[int]int
	top    int
	bottom int
}

// agentDisplayName is the runtime shown in the composer's bottom-left badge
// and in the picker. Empty means this process has not recorded a switch yet.
func (t *tui) agentDisplayName() string {
	if t != nil && t.agentName != "" {
		return t.agentName
	}
	return sweetAgentName()
}

func normalizeAgentName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "sweet", "pi", "default":
		return "sweet"
	case "sweet-go", "go":
		return "sweet-go"
	case "sweet-bolt", "bolt", "pi-bolt":
		return "sweet-bolt"
	case "sweet-pig", "pig", "pig-sweet":
		return "sweet-pig"
	}
	return ""
}

// runAgentSwitchSlash opens the runtime picker, or switches directly when the
// command names one of the runtimes.
func (t *tui) runAgentSwitchSlash(args string) {
	if t.busy || t.compacting {
		t.addSlashNote("请等待当前回合结束后再切换 Agent")
		return
	}
	arg := strings.TrimSpace(args)
	if arg == "" {
		t.agentPicker.open = true
		t.picker.open = false
		t.checklistOpen = false
		t.statsOpen = false
		t.subagentOpen = false
		t.sessionPicker.open = false
		t.agentPicker.cursor = 0
		current := t.agentDisplayName()
		for i, c := range agentChoices {
			if c.Name == current {
				t.agentPicker.cursor = i
				break
			}
		}
		return
	}
	name := normalizeAgentName(arg)
	if name == "" {
		t.addSlashNote("用法：/agent-switch [sweet|sweet-go|sweet-bolt|sweet-pig]")
		return
	}
	t.switchAgent(name)
}

func (t *tui) onAgentPickerKey(k keyEvent) {
	p := &t.agentPicker
	switch k.kind {
	case keyUp:
		if p.cursor > 0 {
			p.cursor--
		} else {
			p.cursor = len(agentChoices) - 1
		}
	case keyDown:
		if p.cursor < len(agentChoices)-1 {
			p.cursor++
		} else {
			p.cursor = 0
		}
	case keyEnter, keyTab:
		ix := p.cursor
		if ix < 0 || ix >= len(agentChoices) {
			ix = 0
		}
		p.open = false
		t.switchAgent(agentChoices[ix].Name)
	case keyEsc, keyCtrlC:
		p.open = false
	}
}

func (t *tui) onAgentPickerMouse(k keyEvent) bool {
	if !t.agentPicker.open {
		return false
	}
	if k.release {
		return true
	}
	switch k.button {
	case 64:
		if t.agentPicker.cursor > 0 {
			t.agentPicker.cursor--
		}
	case 65:
		if t.agentPicker.cursor < len(agentChoices)-1 {
			t.agentPicker.cursor++
		}
	case 0:
		if k.y < t.agentPicker.top || k.y > t.agentPicker.bottom {
			t.agentPicker.open = false
			return true
		}
		if idx, ok := t.agentPicker.hits[k.y]; ok && idx >= 0 && idx < len(agentChoices) {
			t.agentPicker.cursor = idx
			t.agentPicker.open = false
			t.switchAgent(agentChoices[idx].Name)
		}
	}
	return true
}

func (t *tui) agentPickerLines(w int) []sweet.Line {
	if !t.agentPicker.open {
		return nil
	}
	inner := w - 2
	if inner < 16 {
		return nil
	}
	usable := inner - 2
	t.agentPicker.hitRel = map[int]int{}
	border := func(left, right string) sweet.Line {
		return sweet.Line{{Text: left + strings.Repeat("─", inner) + right, Style: "2"}}
	}
	var out []sweet.Line
	out = append(out, border("╭", "╮"))
	addRow := func(spans []sweet.Span) {
		line := sweet.Line{{Text: "│", Style: "2"}, {Text: " "}}
		line = append(line, spans...)
		if pad := usable - spansWidth(spans); pad > 0 {
			line = append(line, sweet.Span{Text: strings.Repeat(" ", pad)})
		}
		line = append(line, sweet.Span{Text: " "}, sweet.Span{Text: "│", Style: "2"})
		out = append(out, line)
	}
	title := "切换 Agent"
	hint := "↑↓ 选择  Enter 切换  Esc 关闭"
	header := []sweet.Span{{Text: title, Style: "1"}}
	if gap := usable - sweet.DisplayWidth(title) - sweet.DisplayWidth(hint); gap >= 2 {
		header = append(header, sweet.Span{Text: strings.Repeat(" ", gap)}, sweet.Span{Text: hint, Style: "2"})
	}
	addRow(header)
	out = append(out, border("├", "┤"))

	current := t.agentDisplayName()
	nameW := usable * 35 / 100
	if nameW < 12 {
		nameW = 12
	}
	descW := usable - nameW - 4
	if descW < 4 {
		descW = 4
	}
	cursor := t.agentPicker.cursor
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= len(agentChoices) {
		cursor = len(agentChoices) - 1
	}
	for i, c := range agentChoices {
		marker, nameStyle := "  ", ""
		if i == cursor {
			marker, nameStyle = "▸ ", "1"
		}
		desc := c.Description
		if c.Name == current {
			desc += " · 当前"
		}
		name := fitText(c.Name, nameW)
		desc = fitText(desc, descW)
		pad := nameW - sweet.DisplayWidth(name) + 2
		if pad < 2 {
			pad = 2
		}
		t.agentPicker.hitRel[len(out)] = i
		addRow([]sweet.Span{
			{Text: marker, Style: "2"},
			{Text: name, Style: nameStyle},
			{Text: strings.Repeat(" ", pad)},
			{Text: desc, Style: "2"},
		})
	}
	out = append(out, border("╰", "╯"))
	return out
}

// runtimeSpec is how one runtime is launched as a Pi RPC process.
type runtimeSpec struct {
	Name string
	Pi   string
	Args []string
	Env  []string
	Dir  string
}

// sharedSessionsRoot is the common area where conversations shared between
// runtimes live. SWEET_SHARED_SESSIONS_DIR overrides it for tests.
func sharedSessionsRoot() (string, error) {
	if v := strings.TrimSpace(os.Getenv("SWEET_SHARED_SESSIONS_DIR")); v != "" {
		return v, nil
	}
	root, err := sweet.DefaultInstallRoot()
	if err != nil || root == "" {
		return "", err
	}
	return filepath.Join(root, "shared-sessions"), nil
}

func resolvePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	if dir, base := filepath.Dir(abs), filepath.Base(abs); dir != "" {
		if realDir, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(realDir, base)
		}
	}
	return abs
}

func inSharedSessions(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	root, err := sharedSessionsRoot()
	if err != nil || root == "" {
		return false
	}
	rel, err := filepath.Rel(resolvePath(root), resolvePath(path))
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func safeSessionFileName(sessionID, sessionFile string) string {
	name := strings.TrimSpace(sessionID)
	if name == "" && sessionFile != "" {
		base := filepath.Base(sessionFile)
		name = strings.TrimSuffix(base, filepath.Ext(base))
	}
	if name == "" {
		name = fmt.Sprintf("session-%d", time.Now().UnixNano())
	}
	var b strings.Builder
	for _, r := range name {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		out = fmt.Sprintf("session-%d", time.Now().UnixNano())
	}
	return out + ".jsonl"
}

func fileSize(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return -1
}

// copyFileAtomic writes src to dst through a temporary file in dst's folder,
// so a crash never leaves a half-written shared session.
func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".sweet-session-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpName, dst)
}

// ensureSharedSession puts the current conversation into the common session
// area and returns the path all runtimes will read and append to. Once the
// session is already shared it is reused as-is, so messages written by every
// runtime stay in one JSONL file.
func ensureSharedSession(sessionFile, sessionID string) (string, error) {
	if inSharedSessions(sessionFile) {
		return sessionFile, nil
	}
	if strings.TrimSpace(sessionFile) == "" {
		return "", fmt.Errorf("当前会话尚未保存到文件，切换会丢失消息")
	}
	root, err := sharedSessionsRoot()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	dest := filepath.Join(root, safeSessionFileName(sessionID, sessionFile))
	// A shared copy may already hold messages written after the runtime's own
	// snapshot was last saved; only replace it when the source is longer.
	if _, err := os.Stat(dest); err == nil {
		if fileSize(dest) >= fileSize(sessionFile) {
			return dest, nil
		}
	}
	if err := copyFileAtomic(sessionFile, dest); err != nil {
		return "", fmt.Errorf("同步会话到公共区域失败：%w", err)
	}
	return dest, nil
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return env[i][len(prefix):]
		}
	}
	return ""
}

// cachedGoToolchainBin finds a newer Go toolchain already unpacked in the
// module cache, so pig's startup extension build does not fall back to an old
// system go when its launcher forces GOTOOLCHAIN=local.
func cachedGoToolchainBin() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	matches, _ := filepath.Glob(filepath.Join(home, "go", "pkg", "mod", "golang.org", "toolchain@v*", "bin"))
	sort.Strings(matches)
	for i := len(matches) - 1; i >= 0; i-- {
		if executableAvailable(filepath.Join(matches[i], "go")) {
			return matches[i]
		}
	}
	return ""
}

func runtimeHome(envKey, dirName string) string {
	if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
		if strings.HasPrefix(v, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				return filepath.Join(home, v[2:])
			}
		}
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return filepath.Join(home, ".local", "share", dirName)
}

func piFlagFromArgs(args []string) string {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--pi" && i+1 < len(args):
			return args[i+1]
		case strings.HasPrefix(args[i], "--pi="):
			return strings.TrimPrefix(args[i], "--pi=")
		}
	}
	return ""
}

// sweetPiPath is the plain Sweet runtime's Pi. When Sweet was launched with an
// explicit plain-runtime --pi we keep that executable; otherwise we use the
// normal default resolution next to the sweet binary.
func sweetPiPath() string {
	if pi := piFlagFromArgs(os.Args); pi != "" && sweetAgentNameForPi(pi) == "sweet" {
		return pi
	}
	if v := os.Getenv("SWEET_PI"); v != "" && sweetAgentNameForPi(v) == "sweet" {
		return v
	}
	return resolvePi()
}

func executableAvailable(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	if !strings.ContainsRune(path, os.PathSeparator) {
		_, err := exec.LookPath(path)
		return err == nil
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

// runtimeSpecFor builds the launch configuration for name, pointing it at the
// shared session file so the new runtime continues the same conversation.
func runtimeSpecFor(name, sessionFile, sessionID string) (runtimeSpec, error) {
	spec := runtimeSpec{Name: name, Dir: launchDir}
	var harnessDir string
	noHarness := false
	switch name {
	case "sweet":
		spec.Pi = sweetPiPath()
	case "sweet-go":
		base := runtimeHome("SWEET_GO_HOME", "sweet-go")
		spec.Pi = filepath.Join(base, "bin", "sweet-go")
		noHarness = true
	case "sweet-pig":
		base := runtimeHome("SWEET_PIG_HOME", "sweet-pig")
		spec.Pi = filepath.Join(base, "bin", "pig-sweet")
		noHarness = true
	case "sweet-bolt":
		base := runtimeHome("SWEET_BOLT_HOME", "sweet-bolt")
		spec.Pi = filepath.Join(base, "pi-bolt", "pi")
		harnessDir = filepath.Join(base, "harness")
	default:
		return spec, fmt.Errorf("未知 Agent：%s", name)
	}
	if !executableAvailable(spec.Pi) {
		return spec, fmt.Errorf("找不到 %s 运行时：%s", name, spec.Pi)
	}
	env := os.Environ()
	env = withoutEnv(env, "SWEET_PI")
	env = withoutEnv(env, "SWEET_HARNESS_DIR")
	switch name {
	case "sweet":
		if v := os.Getenv("SWEET_HARNESS_DIR"); v != "" {
			env = withEnv(env, "SWEET_HARNESS_DIR", v)
		}
	case "sweet-bolt":
		env = withEnv(env, "SWEET_HARNESS_DIR", harnessDir)
	case "sweet-pig":
		// pig-sweet's launcher defaults GOTOOLCHAIN=local, but pig compiles its
		// extensions at startup and their go.mod requires a newer Go. Let Go
		// pick the toolchain, and put an already-cached one first when present.
		env = withEnv(env, "GOTOOLCHAIN", "auto")
		if bin := cachedGoToolchainBin(); bin != "" {
			pathValue := envValue(env, "PATH")
			if pathValue != "" {
				bin += string(os.PathListSeparator) + pathValue
			}
			env = withEnv(env, "PATH", bin)
		}
	}
	var args []string
	if !noHarness {
		if harnessDir != "" {
			args = append(args, sweet.HarnessArgsAt(harnessDir)...)
		} else {
			args = append(args, sweet.HarnessArgs()...)
		}
	}
	if sessionFile != "" {
		args = append(args, "--session", sessionFile)
	} else if sessionID != "" {
		args = append(args, "--session", sessionID)
	}
	spec.Args = args
	spec.Env = env
	return spec, nil
}

func (t *tui) startAgentRuntime(name, sessionFile, sessionID string) (*sweet.Client, error) {
	spec, err := runtimeSpecFor(name, sessionFile, sessionID)
	if err != nil {
		return nil, err
	}
	return sweet.Start(sweet.Config{
		Pi:            spec.Pi,
		Args:          spec.Args,
		Dir:           spec.Dir,
		Env:           spec.Env,
		KeepRawStream: os.Getenv("SWEET_TRACE_STREAM") == "full",
	})
}

// switchAgent moves the running conversation onto another runtime. The
// conversation is first placed in the shared session area, then the old Pi
// process is closed and the new runtime opens the very same session file with
// --session, so no messages are lost and later switches keep appending there.
func (t *tui) switchAgent(name string) bool {
	name = normalizeAgentName(name)
	if name == "" {
		t.addSlashNote("用法：/agent-switch [sweet|sweet-go|sweet-bolt|sweet-pig]")
		return false
	}
	current := t.agentDisplayName()
	if name == current {
		t.addSlashNote("已在使用 " + name)
		return false
	}
	if t.busy || t.compacting {
		t.addSlashNote("请等待当前回合结束后再切换 Agent")
		return false
	}
	sharedFile, err := ensureSharedSession(t.sessionFile, t.sessionID)
	if err != nil {
		t.addSlashNote("切换失败：" + err.Error())
		return false
	}
	spec, err := runtimeSpecFor(name, sharedFile, t.sessionID)
	if err != nil {
		t.addSlashNote("切换失败：" + err.Error())
		return false
	}
	old := t.client
	oldName := current
	if old != nil {
		_ = old.Close()
	}
	client, err := sweet.Start(sweet.Config{
		Pi:            spec.Pi,
		Args:          spec.Args,
		Dir:           spec.Dir,
		Env:           spec.Env,
		KeepRawStream: os.Getenv("SWEET_TRACE_STREAM") == "full",
	})
	var state runtimeState
	if err == nil {
		state, err = readRuntimeState(client, agentRuntimeProbeTimeout)
		if err != nil {
			_ = client.Close()
		}
	}
	if err != nil {
		// The new runtime failed to start or never became ready (for example
		// pig's extension build failed): bring the previous runtime back and
		// keep the TUI alive instead of committing a dead client.
		reason := err.Error()
		restored, rerr := t.startAgentRuntime(oldName, sharedFile, t.sessionID)
		if rerr != nil {
			reason += "；恢复 " + oldName + " 失败：" + rerr.Error()
		} else if rst, perr := readRuntimeState(restored, agentRuntimeProbeTimeout); perr != nil {
			_ = restored.Close()
			reason += "；恢复 " + oldName + " 失败：" + perr.Error()
		} else {
			t.client = restored
			t.sessionFile = sharedFile
			t.agentName = oldName
			currentAgentOverride = oldName
			t.applyRuntimeState(rst)
			t.loadSlashCommands()
		}
		t.addSlashNote("切换失败：" + reason)
		return false
	}
	t.client = client
	t.sessionFile = sharedFile
	t.agentName = name
	currentAgentOverride = name
	t.resetAfterAgentSwitch()
	t.applyRuntimeState(state)
	t.loadSlashCommands()
	if t.trace != nil {
		t.trace.note("agent_changed", map[string]any{
			"agent":        name,
			"session_file": sharedFile,
		})
	}
	t.addSlashNote("已切换到 " + name)
	return true
}

// resetAfterAgentSwitch clears per-process run state while keeping the
// displayed transcript and the shared session.
func (t *tui) resetAfterAgentSwitch() {
	t.busy = false
	t.compacting = false
	t.streaming = false
	t.aborting = false
	t.abortNoted = false
	t.statusOverride = ""
	t.exitMessage = ""
	t.phase = phaseNone
	t.callingTool = ""
	t.retryAttempt = 0
	t.retryError = ""
	t.pendingError = ""
	t.parseErrorSeen = false
	t.thinkStarted = time.Time{}
	t.streamIdx = -1
	t.thinkIdx = -1
	t.toolStarts = map[string]time.Time{}
	t.nestedStarts = nil
	t.queued = nil
}

type runtimeState struct {
	Model *struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Provider      string `json:"provider"`
		ContextWindow int    `json:"contextWindow"`
	} `json:"model"`
	ThinkingLevel string `json:"thinkingLevel"`
	SessionFile   string `json:"sessionFile"`
	SessionID     string `json:"sessionId"`
}

const agentRuntimeProbeTimeout = 60 * time.Second

// readRuntimeState asks a freshly started runtime for its session state. A
// runtime that exits during startup (for example because an extension build
// failed) returns its stderr as the error instead of being treated as live.
func readRuntimeState(client *sweet.Client, timeout time.Duration) (runtimeState, error) {
	var state runtimeState
	if client == nil {
		return state, fmt.Errorf("运行时未启动")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	resp, err := client.Call(ctx, map[string]any{"type": "get_state"})
	if err != nil {
		if reason := strings.TrimSpace(client.StderrText()); reason != "" {
			return state, fmt.Errorf("%s", errorSummary(reason, err.Error()))
		}
		return state, err
	}
	if !resp.Success {
		if resp.Error != "" {
			return state, fmt.Errorf("%s", resp.Error)
		}
		return state, fmt.Errorf("运行时未返回会话状态")
	}
	if err := json.Unmarshal(resp.Data, &state); err != nil {
		return state, fmt.Errorf("无法解析运行时状态：%w", err)
	}
	return state, nil
}

func (t *tui) applyRuntimeState(state runtimeState) {
	if state.Model != nil {
		t.modelID, t.modelProvider = state.Model.ID, state.Model.Provider
		if state.Model.ContextWindow > 0 {
			t.contextWindow = state.Model.ContextWindow
		}
		if state.Model.Name != "" {
			t.model = state.Model.Name
		} else if state.Model.ID != "" {
			t.model = state.Model.ID
		}
	}
	t.thinking = state.ThinkingLevel
	if state.SessionID != "" {
		t.sessionID = state.SessionID
	}
	if state.SessionFile != "" {
		t.sessionFile = state.SessionFile
	}
}

// refreshAgentState reads the new runtime's live state and command list
// without replaying history into the transcript (which is already shown).
func (t *tui) refreshAgentState() {
	if t.client == nil {
		return
	}
	if state, err := readRuntimeState(t.client, 5*time.Second); err == nil {
		t.applyRuntimeState(state)
	}
	t.loadSlashCommands()
}
