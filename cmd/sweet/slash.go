package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

// slashCommand is one entry in the composer's slash-command palette. Builtin
// commands are handled locally in Sweet; extension, prompt-template and skill
// commands are discovered from Pi and sent to Pi as a normal prompt.
type slashCommand struct {
	Name        string
	Description string
	ArgHint     string
	Source      string
	Builtin     bool
}

var builtinSlashCommands = []slashCommand{
	{Name: "model", Description: "选择模型或按名称切换", ArgHint: "[provider/model]", Builtin: true},
	{Name: "thinking", Description: "设置或切换思考强度", ArgHint: "[level]", Builtin: true},
	{Name: "new", Description: "开始新会话", Builtin: true},
	{Name: "compact", Description: "压缩对话上下文", ArgHint: "[instructions]", Builtin: true},
	{Name: "tree", Description: "浏览会话树，切换分支或回到旧消息", Builtin: true},
	{Name: "fork", Description: "从历史用户消息创建新分支", Builtin: true},
	{Name: "autocompact", Description: "上下文达到阈值时自动压缩", ArgHint: "[percent|off]", Builtin: true},
	{Name: "resume", Description: "恢复历史会话", ArgHint: "[名称或 ID]", Builtin: true},
	{Name: "tools", Description: "显示或隐藏工具调用摘要", ArgHint: "[on|off]", Builtin: true},
	{Name: "stats", Description: "切换会话统计面板", Builtin: true},
	{Name: "copy", Description: "复制最后一条回复", Builtin: true},
	{Name: "name", Description: "设置会话显示名称", ArgHint: "<name>", Builtin: true},
	{Name: "switch", Description: "把当前会话换到另一种载体", ArgHint: "[app|cli]", Builtin: true},
	{Name: "agent-switch", Description: "切换不同的 Agent 运行时", ArgHint: "[名称]", Builtin: true},
	{Name: "reload", Description: "重载最新版本的 Sweet 并保留当前会话（重启 Pi，重新扫描 skills/扩展）", Builtin: true},
	{Name: "export", Description: "将会话导出为 HTML", ArgHint: "[path]", Builtin: true},
	{Name: "help", Description: "列出可用命令", Builtin: true},
	{Name: "hotkeys", Description: "查看键盘快捷键", Builtin: true},
	{Name: "quit", Description: "退出 Sweet", Builtin: true},
}

func (t *tui) slashCommandList() []slashCommand {
	if len(t.slashCmds) > 0 {
		return t.slashCmds
	}
	return builtinSlashCommands
}

// loadSlashCommands refreshes the palette from Pi so extension commands,
// prompt templates and skills appear alongside Sweet's built-in commands.
func (t *tui) loadSlashCommands() {
	cmds := append([]slashCommand(nil), builtinSlashCommands...)
	if t.client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if resp, err := t.client.Call(ctx, map[string]any{"type": "get_commands"}); err == nil && resp.Success {
			var data struct {
				Commands []struct {
					Name        string `json:"name"`
					Description string `json:"description"`
					Source      string `json:"source"`
				} `json:"commands"`
			}
			if json.Unmarshal(resp.Data, &data) == nil {
				seen := make(map[string]bool, len(cmds))
				for _, c := range cmds {
					seen[strings.ToLower(c.Name)] = true
				}
				var extra []slashCommand
				for _, c := range data.Commands {
					name := strings.TrimSpace(c.Name)
					if name == "" || strings.EqualFold(name, sweetTreeCommand) || seen[strings.ToLower(name)] {
						continue
					}
					seen[strings.ToLower(name)] = true
					src := c.Source
					if src == "" {
						src = "extension"
					}
					extra = append(extra, slashCommand{Name: name, Description: c.Description, Source: src})
				}
				sort.Slice(extra, func(i, j int) bool {
					return strings.ToLower(extra[i].Name) < strings.ToLower(extra[j].Name)
				})
				cmds = append(cmds, extra...)
			}
		}
	}
	t.slashCmds = cmds
}

func (t *tui) slashQuery() (string, bool) {
	s := string(t.input)
	if !strings.HasPrefix(s, "/") {
		return "", false
	}
	if strings.IndexAny(s[1:], " \t\n") >= 0 {
		return "", false
	}
	return s[1:], true
}

func (t *tui) slashMatches() []slashCommand {
	if t.slashDismissed {
		return nil
	}
	q, ok := t.slashQuery()
	if !ok {
		return nil
	}
	q = strings.ToLower(q)
	var prefix, rest []slashCommand
	for _, c := range t.slashCommandList() {
		n := strings.ToLower(c.Name)
		if q == "" || strings.HasPrefix(n, q) {
			prefix = append(prefix, c)
		} else if strings.Contains(n, q) {
			rest = append(rest, c)
		}
	}
	if len(prefix) > 0 {
		return prefix
	}
	return rest
}

func (t *tui) slashVisible() bool {
	return len(t.slashMatches()) > 0
}

func (t *tui) slashSelected(n int) int {
	if n <= 0 {
		return 0
	}
	i := t.slashIndex
	if i < 0 {
		i = 0
	}
	if i >= n {
		i = n - 1
	}
	return i
}

func (t *tui) slashInputChanged() {
	t.slashDismissed = false
	t.slashIndex = 0
	t.slashScroll = 0
}

func (t *tui) completeSlash(matches []slashCommand) {
	if len(matches) == 0 {
		return
	}
	cmd := matches[t.slashSelected(len(matches))]
	text := "/" + cmd.Name + " "
	t.input = []rune(text)
	t.cursor = len(t.input)
	t.histIdx = len(t.history)
	t.slashDismissed = true
}

func (t *tui) clearSlashInput() {
	t.input = nil
	t.cursor = 0
	t.images = nil
	t.scroll = 0
	t.histIdx = len(t.history)
	t.slashIndex = 0
	t.slashScroll = 0
	t.slashDismissed = false
}

func (t *tui) executeSlashCommand(cmd slashCommand, args string) {
	if !cmd.Builtin {
		text := "/" + cmd.Name
		if args != "" {
			text += " " + args
		}
		t.input = []rune(text)
		t.cursor = len(t.input)
		t.slashDismissed = true
		t.submit()
		return
	}
	t.clearSlashInput()
	t.runBuiltinSlash(strings.ToLower(cmd.Name), strings.TrimSpace(args))
}

func parseSlash(text string) (name, args string, ok bool) {
	s := strings.TrimSpace(text)
	if !strings.HasPrefix(s, "/") {
		return "", "", false
	}
	if len(s) == 1 {
		return "", "", true
	}
	body := s[1:]
	if i := strings.IndexAny(body, " \t\n"); i >= 0 {
		return body[:i], strings.TrimSpace(body[i+1:]), true
	}
	name, args = body, ""
	ok = true
	return
}

// handleSlashSubmit handles built-in commands and the /session alias.
// Dynamic Pi commands and anything else that starts with "/" return false so
// the normal prompt path sends the text to Pi: only recognized commands are
// commands, everything else is ordinary text.
func (t *tui) handleSlashSubmit(text string) bool {
	name, args, ok := parseSlash(text)
	if !ok {
		return false
	}
	if name == "" {
		t.clearSlashInput()
		t.addSlashNote("输入 / 选择命令，或输入 /help 查看命令列表。")
		return true
	}
	for _, c := range builtinSlashCommands {
		if strings.EqualFold(c.Name, name) {
			t.clearSlashInput()
			t.runBuiltinSlash(strings.ToLower(c.Name), args)
			return true
		}
	}
	// /session is kept as a compatibility alias for /stats without taking a
	// palette row.
	if strings.EqualFold(name, "session") {
		t.clearSlashInput()
		t.runBuiltinSlash("session", args)
		return true
	}
	for _, c := range t.slashCommandList() {
		if !c.Builtin && strings.EqualFold(c.Name, name) {
			return false
		}
	}
	// Not a recognized command: keep it as ordinary prompt text (absolute
	// paths, snippets, or an unknown slash form all go to Pi unchanged).
	return false
}

func (t *tui) addSlashNote(text string) {
	t.items = append(t.items, item{kind: itemNote, text: text})
}

func (t *tui) showSlashHelp() {
	var parts []string
	for _, c := range t.slashCommandList() {
		s := "/" + c.Name
		if c.ArgHint != "" {
			s += " " + c.ArgHint
		}
		parts = append(parts, s)
	}
	t.addSlashNote("命令：" + strings.Join(parts, " · "))
}

func (t *tui) runBuiltinSlash(name, args string) {
	switch name {
	case "model":
		if args == "" {
			t.openPicker()
			return
		}
		t.runModelSlash(args)
	case "thinking":
		t.runThinkingSlash(args)
	case "new":
		t.callSlash("new", map[string]any{"type": "new_session"}, 15*time.Second, "")
	case "tree":
		if t.busy || t.compacting {
			t.addSlashNote("请等待当前回合结束后再查看会话树")
			return
		}
		t.callSlash("tree-data", map[string]any{"type": "get_tree"}, 5*time.Second, "")
	case "resume":
		t.runResumeSlash(args)
	case "fork":
		if t.busy || t.compacting {
			t.addSlashNote("请等待当前回合结束后再创建分支")
			return
		}
		t.callSlash("fork-data", map[string]any{"type": "get_fork_messages"}, 5*time.Second, "")
	case "compact":
		if t.compacting {
			t.addSlashNote("已在压缩中")
			return
		}
		cmd := map[string]any{"type": "compact"}
		if args != "" {
			cmd["customInstructions"] = args
		}
		t.callSlash("compact", cmd, 120*time.Second, "")
	case "autocompact":
		t.runAutoCompactSlash(args)
	case "tools":
		t.runToolsSlash(args)
	case "session", "stats":
		t.picker.open = false
		t.checklistOpen = false
		t.statsOpen = !t.statsOpen
	case "copy":
		if t.lastAnswer != "" {
			if err := writeClipboard(t.lastAnswer); err != nil {
				t.statusOverride = "复制失败"
				t.addSlashNote("复制失败：" + err.Error())
			} else {
				t.statusOverride = "已复制"
			}
			return
		}
		t.callSlash("copy", map[string]any{"type": "get_last_assistant_text"}, 5*time.Second, "")
	case "name":
		if args == "" {
			t.addSlashNote("用法：/name <name>")
			return
		}
		t.callSlash("name", map[string]any{"type": "set_session_name", "name": args}, 10*time.Second, args)
	case "export":
		cmd := map[string]any{"type": "export_html"}
		if args != "" {
			cmd["outputPath"] = args
		}
		t.callSlash("export", cmd, 30*time.Second, args)
	case "help":
		t.showSlashHelp()
	case "hotkeys":
		t.addSlashNote("按键：Ctrl+P 模型 · Ctrl+T 统计 · Ctrl+O 工具 · Ctrl+V 粘贴图片 · Ctrl+C 中止 · Ctrl+D 退出 · /tools 显示或隐藏工具调用")
	case "switch":
		t.runSwitchSlash(args)
	case "agent-switch":
		t.runAgentSwitchSlash(args)
	case "reload":
		t.runReloadSlash()
	case "quit":
		t.quit = true
	default:
		t.addSlashNote("未知命令：/" + name)
	}
}

// runSwitchSlash hands this conversation to the other carrier. Both run the
// same Pi session, so only the carrier changes: /switch app opens the Sweet
// App pane in the same Gexi window, /switch cli is where Sweet already is.
func (t *tui) runSwitchSlash(args string) {
	target := strings.ToLower(strings.TrimSpace(args))
	switch target {
	case "", "app", "sweet-app", "sweetapp", "gui":
		if os.Getenv("GEXI_SOCKET") == "" || os.Getenv("GEXI_PANE") == "" {
			t.addSlashNote("不在 Gexi 窗口里，无法切换到 Sweet App")
			return
		}
		if t.busy || t.compacting {
			t.addSlashNote("请等待当前回合结束后再切换")
			return
		}
		dir, _ := os.Getwd()
		params := map[string]any{
			"pane":        os.Getenv("GEXI_PANE"),
			"session":     t.sessionID,
			"sessionFile": t.sessionFile,
			"cwd":         dir,
		}
		if err := callGexiRPC("sweet.switch", params); err != nil {
			t.addSlashNote("切换失败：" + err.Error())
			return
		}
		t.addSlashNote("已切换到 Sweet App")
		t.quit = true
	case "cli", "tui", "terminal":
		t.addSlashNote("已经在 CLI 里了")
	default:
		t.addSlashNote("用法：/switch app 或 /switch cli")
	}
}

// runAutoCompactSlash shows or changes the context-usage threshold checked
// after each settled turn and before a submitted message is sent. Zero
// disables auto compaction.
func (t *tui) runAutoCompactSlash(args string) {
	arg := strings.ToLower(strings.TrimSpace(args))
	if arg == "" {
		if t.autoCompactPercent > 0 {
			t.addSlashNote(fmt.Sprintf("自动压缩阈值：%d%%", t.autoCompactPercent))
		} else {
			t.addSlashNote("自动压缩阈值：关闭 · 用法：/autocompact <1-99> | off")
		}
		return
	}
	if arg == "off" || arg == "disable" || arg == "disabled" || arg == "0" {
		t.autoCompactPercent = 0
		if err := t.saveCurrentSettings(); err != nil {
			t.addSlashNote("无法保存设置：" + err.Error())
			return
		}
		t.addSlashNote("自动压缩阈值：关闭")
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(arg, "%")))
	if err != nil || n < 1 || n > 99 {
		t.addSlashNote("用法：/autocompact <1-99> | off")
		return
	}
	t.autoCompactPercent = n
	if err := t.saveCurrentSettings(); err != nil {
		t.addSlashNote("无法保存设置：" + err.Error())
		return
	}
	t.addSlashNote(fmt.Sprintf("自动压缩阈值：%d%%", n))
}

// runToolsSlash shows or hides the tool-call summary rows and saves the
// preference so the next Sweet session keeps it.
func (t *tui) runToolsSlash(args string) {
	show := t.showTools
	switch strings.ToLower(strings.TrimSpace(args)) {
	case "", "toggle":
		show = !t.showTools
	case "on", "show", "true", "1":
		show = true
	case "off", "hide", "false", "0":
		show = false
	default:
		t.addSlashNote("用法：/tools [on|off]")
		return
	}
	t.showTools = show
	if show {
		t.addSlashNote("已显示工具调用摘要")
	} else {
		t.addSlashNote("已隐藏工具调用摘要")
	}
	if err := t.saveCurrentSettings(); err != nil {
		t.addSlashNote("无法保存设置：" + err.Error())
	}
}

func (t *tui) runThinkingSlash(args string) {
	if t.client == nil {
		t.addSlashNote("未连接到 Pi")
		return
	}
	level := strings.ToLower(strings.TrimSpace(args))
	if level == "" {
		t.callSlash("thinking", map[string]any{"type": "cycle_thinking_level"}, 10*time.Second, "")
		return
	}
	t.callSlash("thinking", map[string]any{"type": "set_thinking_level", "level": level}, 10*time.Second, level)
}

func (t *tui) runModelSlash(args string) {
	if t.client == nil {
		t.addSlashNote("未连接到 Pi")
		return
	}
	target := strings.TrimSpace(args)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, err := t.client.Call(ctx, map[string]any{"type": "get_available_models"})
		if err != nil {
			t.responses <- cmdResult{kind: "slash:model", err: err}
			return
		}
		if !resp.Success {
			t.responses <- cmdResult{kind: "slash:model", resp: resp}
			return
		}
		var data struct {
			Models []modelInfo `json:"models"`
		}
		if err := json.Unmarshal(resp.Data, &data); err != nil {
			t.responses <- cmdResult{kind: "slash:model", err: err}
			return
		}
		var chosen *modelInfo
		for i := range data.Models {
			m := &data.Models[i]
			if strings.EqualFold(target, m.ID) ||
				strings.EqualFold(target, m.Provider+"/"+m.ID) ||
				strings.EqualFold(target, m.Name) {
				chosen = m
				break
			}
		}
		if chosen == nil {
			t.responses <- cmdResult{kind: "slash:model", err: fmt.Errorf("未找到模型 %q", target)}
			return
		}
		setResp, setErr := t.client.Call(ctx, map[string]any{
			"type":     "set_model",
			"provider": chosen.Provider,
			"modelId":  chosen.ID,
		})
		t.responses <- cmdResult{kind: "slash:model", resp: setResp, err: setErr}
	}()
}

func (t *tui) callSlash(action string, cmd map[string]any, timeout time.Duration, payload string) {
	if t.client == nil {
		t.addSlashNote("未连接到 Pi")
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		resp, err := t.client.Call(ctx, cmd)
		t.responses <- cmdResult{kind: "slash:" + action, resp: resp, err: err, payload: payload}
	}()
}

func (t *tui) resetSessionView() {
	t.items = nil
	t.streamIdx, t.thinkIdx = -1, -1
	t.resetTranscriptMemory()
	t.stats = sessionStats{}
	t.turnBase = sessionStats{}
	t.tokens = 0
	t.contextTokens = 0
	t.contextWindow = 0
	t.contextKnown = false
	t.thinkingTokens = 0
	t.thinkText, t.thinkBuf = "", nil
	t.thinkCJK, t.thinkOther = 0, 0
	t.lastAnswer = ""
	t.sessionID, t.sessionFile = "", ""
	t.busy = false
	t.streaming = false
	t.statusOverride = ""
	t.compacting = false
	t.compactionStarted = time.Time{}
	t.compactionErr = ""
	t.compactionAborted = false
	t.compactionEventSeen = false
	t.queued = nil
	t.statsOpen = false
	t.checklist = nil
	t.checklistOpen = false
	t.checklistScroll = 0
	t.subagentOpen = false
	t.subagentDetail = false
	t.subagentSelected = 0
	t.subagentScroll = 0
	t.subagentDetailScroll = 0
	t.subagentHits = nil
	t.subagentHitRel = nil
	t.sessionPicker.open = false
	t.treeNavReady = false
	t.treeNavText = ""
	t.toolStarts = map[string]time.Time{}
	t.nestedStarts = map[string]nestedToolStart{}
	t.thinkStarted = time.Time{}
	t.requestStarted = time.Time{}
	t.resetReplyTiming()
	t.scroll = 0
}

func (t *tui) onSlashResponse(r cmdResult) {
	action := strings.TrimPrefix(r.kind, "slash:")
	if r.err != nil {
		if action == "compact" {
			if alreadyCompactedReason(r.err.Error()) {
				t.finishAlreadyCompacted()
				t.addSlashNote("上下文已是压缩状态，无需重复压缩")
				return
			}
			if t.compacting && !t.compactionEventSeen {
				t.failCompactionRequest("压缩请求失败：" + r.err.Error())
				return
			}
			if t.compacting || t.compactionErr != "" {
				return
			}
		}
		t.addSlashNote("错误：" + r.err.Error())
		return
	}
	if !r.resp.Success {
		if action == "compact" {
			msg := r.resp.Error
			if msg == "" {
				msg = "Pi 拒绝了该命令"
			}
			if alreadyCompactedReason(msg) {
				t.finishAlreadyCompacted()
				t.addSlashNote("上下文已是压缩状态，无需重复压缩")
				return
			}
			if t.compacting && !t.compactionEventSeen {
				t.failCompactionRequest("压缩请求失败：" + msg)
				return
			}
			if t.compacting || t.compactionErr != "" {
				return
			}
			t.addSlashNote("错误：" + msg)
			return
		}
		msg := r.resp.Error
		if msg == "" {
			msg = "Pi 拒绝了该命令"
		}
		t.addSlashNote("错误：" + msg)
		return
	}
	switch action {
	case "model":
		var m struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			Provider      string `json:"provider"`
			ContextWindow int    `json:"contextWindow"`
		}
		if json.Unmarshal(r.resp.Data, &m) == nil {
			if m.ID != "" {
				t.modelID = m.ID
			}
			if m.Provider != "" {
				t.modelProvider = m.Provider
			}
			if m.ContextWindow > 0 {
				t.contextWindow = m.ContextWindow
			}
			if m.Name != "" {
				t.model = m.Name
			} else if m.ID != "" {
				t.model = m.ID
			}
			name := t.model
			if name == "" {
				name = m.ID
			}
			t.trace.note("model_changed", map[string]any{"model": m.ID, "provider": m.Provider})
			t.addSlashNote("模型：" + name)
		}
	case "thinking":
		level := r.payload
		if level == "" {
			var data struct {
				Level string `json:"level"`
			}
			if json.Unmarshal(r.resp.Data, &data) == nil {
				level = data.Level
			}
		}
		if level == "" {
			level = t.thinking
		}
		if level != "" {
			t.thinking = level
			t.trace.note("thinking_changed", map[string]any{"level": level})
			t.addSlashNote("思考强度：" + level)
		} else {
			t.addSlashNote("思考强度未改变")
		}
	case "new":
		var data struct {
			Cancelled bool `json:"cancelled"`
		}
		_ = json.Unmarshal(r.resp.Data, &data)
		if data.Cancelled {
			t.addSlashNote("已取消新建会话")
			return
		}
		t.resetSessionView()
		t.loadState()
		t.addSlashNote("已开始新会话")
	case "resume":
		var data struct {
			Cancelled bool `json:"cancelled"`
		}
		_ = json.Unmarshal(r.resp.Data, &data)
		if data.Cancelled {
			t.addSlashNote("已取消恢复会话")
			return
		}
		note := "已恢复会话"
		if r.payload != "" {
			note += "：" + r.payload
		}
		if t.trace != nil {
			t.trace.note("session_resumed", map[string]any{"session": r.payload})
		}
		t.sessionReload("", note)
	case "tree-data":
		if choices := parseSessionTreeChoices(r.resp.Data); len(choices) > 0 {
			t.openSessionPicker(sessionPickerTree, choices)
		} else {
			t.addSlashNote("当前会话还没有可切换的记录")
		}
	case "fork-data":
		if choices := parseForkChoices(r.resp.Data); len(choices) > 0 {
			t.openSessionPicker(sessionPickerFork, choices)
		} else {
			t.addSlashNote("还没有可从历史创建分支的消息")
		}
	case "tree-nav":
		if !t.treeNavReady {
			return
		}
		text := t.treeNavText
		note := "已切换分支"
		if text != "" {
			note = "已切回该消息，原文已放回输入框；原分支仍留在会话树中"
		} else {
			note = "已切换分支，原分支仍留在会话树中"
		}
		t.sessionReload(text, note)
	case "fork":
		var data struct {
			Text      string `json:"text"`
			Cancelled bool   `json:"cancelled"`
		}
		_ = json.Unmarshal(r.resp.Data, &data)
		if data.Cancelled {
			t.addSlashNote("已取消创建分支")
			return
		}
		note := "已创建分支，原会话保留"
		if data.Text != "" {
			note = "已创建分支，选中的消息已放回输入框；原会话保留"
		}
		t.sessionReload(data.Text, note)
	case "compact":
		if t.compactionErr != "" {
			return
		}
		var data struct {
			TokensBefore         int `json:"tokensBefore"`
			EstimatedTokensAfter int `json:"estimatedTokensAfter"`
		}
		msg := "上下文已压缩"
		if json.Unmarshal(r.resp.Data, &data) == nil && data.TokensBefore > 0 {
			if data.EstimatedTokensAfter > 0 {
				msg += fmt.Sprintf(" · %d → 约 %d 词元", data.TokensBefore, data.EstimatedTokensAfter)
			} else {
				msg += fmt.Sprintf(" · 压缩前 %d 词元", data.TokensBefore)
			}
		}
		t.contextTokens = 0
		t.contextKnown = false
		t.addSlashNote(msg)
	case "copy":
		var data struct {
			Text *string `json:"text"`
		}
		if json.Unmarshal(r.resp.Data, &data) == nil && data.Text != nil && *data.Text != "" {
			if err := writeClipboard(*data.Text); err != nil {
				t.statusOverride = "复制失败"
				t.addSlashNote("复制失败：" + err.Error())
			} else {
				t.statusOverride = "已复制"
			}
		} else {
			t.addSlashNote("没有可复制的回复")
		}
	case "name":
		if r.payload != "" {
			t.addSlashNote("会话已重命名为 " + r.payload)
		}
	case "export":
		var data struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(r.resp.Data, &data) == nil && data.Path != "" {
			t.addSlashNote("已导出到 " + data.Path)
		} else {
			t.addSlashNote("会话已导出")
		}
	}
}

func slashSourceLabel(source string) string {
	switch source {
	case "prompt":
		return "提示词"
	case "extension":
		return "扩展"
	case "skill":
		return "技能"
	case "builtin":
		return "内置"
	}
	return source
}

func (t *tui) slashLines(w int) []sweet.Line {
	matches := t.slashMatches()
	if len(matches) == 0 {
		return nil
	}
	inner := w - 2
	if inner < 16 {
		return nil
	}
	usable := inner - 2
	t.slashHitRel = map[int]int{}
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
	title := "命令"
	hint := "↑↓ 选择  Tab 补全  Enter 执行  Esc 关闭"
	header := []sweet.Span{{Text: title, Style: "1"}}
	if gap := usable - sweet.DisplayWidth(title) - sweet.DisplayWidth(hint); gap >= 2 {
		header = append(header, sweet.Span{Text: strings.Repeat(" ", gap)}, sweet.Span{Text: hint, Style: "2"})
	}
	addRow(header)
	out = append(out, border("├", "┤"))

	const maxRows = 7
	cursor := t.slashSelected(len(matches))
	start := t.slashScroll
	if cursor < start {
		start = cursor
	}
	if cursor >= start+maxRows {
		start = cursor - maxRows + 1
	}
	if start > len(matches)-maxRows {
		start = len(matches) - maxRows
	}
	if start < 0 {
		start = 0
	}
	t.slashScroll = start

	nameW := usable * 40 / 100
	if nameW < 6 {
		nameW = 6
	}
	descW := usable - nameW - 4
	if descW < 4 {
		descW = 4
		nameW = usable - descW - 4
		if nameW < 4 {
			nameW = 4
		}
	}
	for i := start; i < len(matches) && i < start+maxRows; i++ {
		c := matches[i]
		marker, nameStyle := "  ", ""
		if i == cursor {
			marker, nameStyle = "▸ ", "1"
		}
		name := fitText("/"+c.Name, nameW)
		desc := c.Description
		if c.ArgHint != "" {
			if desc != "" {
				desc = c.ArgHint + " · " + desc
			} else {
				desc = c.ArgHint
			}
		}
		if c.Source != "" && c.Source != "builtin" {
			source := slashSourceLabel(c.Source)
			if desc != "" {
				desc += " · " + source
			} else {
				desc = source
			}
		}
		desc = fitText(desc, descW)
		pad := nameW - sweet.DisplayWidth(name) + 2
		if pad < 2 {
			pad = 2
		}
		t.slashHitRel[len(out)] = i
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
