package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

var timeNow = time.Now

// setupCommandPattern recognizes package installs and downloads so timing can
// separate setup work from ordinary commands. It is only used for metrics and
// for Plan D's setup budget, never to forbid a task-specific command.
var setupCommandPattern = regexp.MustCompile(`(?i)(^|[;&|]\s*|\n\s*)(sudo\s+)?(apt-get|apt|pip3?|python3?[ \t]+-m[ \t]+pip|npm|pnpm|yarn|brew|cargo|go|gem|composer|bundle|nvm|rustup)[ \t]+(install|ci|add|update|upgrade)\b|(^|[;&|]\s*|\n\s*)(sudo\s+)?uv[ \t]+(pip[ \t]+)?(install|add)\b|(^|[;&|]\s*|\n\s*)(sudo\s+)?git[ \t]+clone\b|(^|[;&|]\s*|\n\s*)(sudo\s+)?(curl|wget)\b`)

func isSetupCommand(command string) bool {
	return setupCommandPattern.MatchString(command)
}

// commandFromArgs reads the bash command from a tool_execution_start args blob.
func commandFromArgs(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var args struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return ""
	}
	return args.Command
}

// subagentUsage is the token and cost accounting pi-subagents reports for one
// child run.
type subagentUsage struct {
	Input      int     `json:"input"`
	Output     int     `json:"output"`
	CacheRead  int     `json:"cacheRead"`
	CacheWrite int     `json:"cacheWrite"`
	Cost       float64 `json:"cost"`
	Turns      int     `json:"turns"`
}

// subagentChild is one child under a subagent tool call. Live progress
// updates and the final result fill different subsets of these fields, so a
// zero value means "not reported yet" rather than "empty".
type subagentChild struct {
	Index        int            `json:"index"`
	Agent        string         `json:"agent"`
	Label        string         `json:"label,omitempty"`
	Task         string         `json:"task,omitempty"`
	Status       string         `json:"status,omitempty"`
	Model        string         `json:"model,omitempty"`
	Thinking     string         `json:"thinking,omitempty"`
	ToolCount    int            `json:"toolCount,omitempty"`
	Tokens       int            `json:"tokens,omitempty"`
	DurationMs   int64          `json:"durationMs,omitempty"`
	RecentTools  []string       `json:"recentTools,omitempty"`
	RecentOutput []string       `json:"recentOutput,omitempty"`
	Usage        *subagentUsage `json:"usage,omitempty"`
	Output       string         `json:"finalOutput,omitempty"`
	Error        string         `json:"error,omitempty"`
	ExitCode     *int           `json:"exitCode,omitempty"`
	Progress     *subagentChild `json:"progress,omitempty"`
	// Workflow child rows use state and childId instead of status/index.
	State   string `json:"state,omitempty"`
	ChildID string `json:"childId,omitempty"`
}

// subagentArgs is the subset of the subagent tool's arguments the transcript
// can show before the first progress update arrives.
type subagentArgs struct {
	Agent    string          `json:"agent"`
	Task     string          `json:"task"`
	Label    string          `json:"label,omitempty"`
	Workflow json.RawMessage `json:"workflow,omitempty"`
	Args     struct {
		Tasks []struct {
			Agent string `json:"agent"`
			Task  string `json:"task"`
			Label string `json:"label,omitempty"`
		} `json:"tasks"`
	} `json:"args"`
}

// subagentUpdate is the part of tool_execution_update.partialResult this
// front end reads.
type subagentUpdate struct {
	Details struct {
		Mode             string          `json:"mode"`
		Progress         []subagentChild `json:"progress"`
		Results          []subagentChild `json:"results"`
		WorkflowChildren *struct {
			Children []subagentChild `json:"children"`
		} `json:"workflowChildren"`
	} `json:"details"`
}

// startSubagentCall fills a subagent tool call with the children its
// arguments already name, before Pi sends any progress update.
func startSubagentCall(tc *toolCall, raw json.RawMessage) {
	var a subagentArgs
	if len(raw) == 0 || json.Unmarshal(raw, &a) != nil {
		return
	}
	tc.subagentMode = "single"
	if len(a.Workflow) > 0 {
		var wf string
		if json.Unmarshal(a.Workflow, &wf) == nil && wf != "" {
			tc.subagentMode = wf
		} else if string(a.Workflow) == "true" {
			tc.subagentMode = "workflow"
		}
	}
	if len(a.Args.Tasks) > 0 {
		for i, task := range a.Args.Tasks {
			tc.subagents = append(tc.subagents, subagentChild{
				Index:  i,
				Agent:  task.Agent,
				Task:   task.Task,
				Label:  task.Label,
				Status: "queued",
			})
		}
		tc.args = subagentArgsSummary(tc.subagents, tc.subagentMode)
		return
	}
	if a.Agent != "" {
		tc.subagents = []subagentChild{{
			Index:  0,
			Agent:  a.Agent,
			Task:   a.Task,
			Label:  a.Label,
			Status: "running",
		}}
		tc.args = subagentArgsSummary(tc.subagents, tc.subagentMode)
		return
	}
	tc.args = subagentArgsSummary(nil, tc.subagentMode)
}

// subagentArgsSummary is the one-line label for a subagent call's arguments.
func subagentArgsSummary(children []subagentChild, mode string) string {
	switch len(children) {
	case 0:
		if mode != "" && mode != "single" {
			return subagentModeLabel(mode)
		}
		return "子代理"
	case 1:
		c := children[0]
		label := c.Agent
		if label == "" {
			label = "子代理"
		}
		if task := oneLine(c.Task); task != "" {
			return label + "：" + truncate(task, 72)
		}
		return label
	default:
		counts := map[string]int{}
		var order []string
		for _, c := range children {
			name := c.Agent
			if name == "" {
				name = "子代理"
			}
			if counts[name] == 0 {
				order = append(order, name)
			}
			counts[name]++
		}
		var parts []string
		for _, name := range order {
			parts = append(parts, fmt.Sprintf("%s × %d", name, counts[name]))
		}
		return strings.Join(parts, "、")
	}
}

func subagentModeLabel(mode string) string {
	switch mode {
	case "single":
		return "单个"
	case "parallel":
		return "并行"
	case "workflow":
		return "工作流"
	}
	return mode
}

// applySubagentUpdate merges one progress or result payload into the call.
func (tc *toolCall) applySubagentUpdate(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var upd subagentUpdate
	if json.Unmarshal(raw, &upd) != nil {
		return
	}
	det := upd.Details
	var children []subagentChild
	switch {
	case det.WorkflowChildren != nil && len(det.WorkflowChildren.Children) > 0:
		children = det.WorkflowChildren.Children
	case len(det.Progress) > 0:
		children = det.Progress
	case len(det.Results) > 0:
		children = det.Results
	}
	if len(children) == 0 {
		return
	}
	for len(tc.subagents) < len(children) {
		tc.subagents = append(tc.subagents, subagentChild{Index: len(tc.subagents)})
	}
	for i := range children {
		incoming := children[i]
		incoming.Index = i
		mergeSubagentChild(&tc.subagents[i], incoming)
	}
	if tc.args == "" || len(tc.subagents) > 1 || tc.subagentMode == "single" {
		tc.args = subagentArgsSummary(tc.subagents, tc.subagentMode)
	}
}

func mergeSubagentChild(dst *subagentChild, src subagentChild) {
	if src.Agent != "" {
		dst.Agent = src.Agent
	}
	if src.Label != "" {
		dst.Label = src.Label
	}
	if src.Task != "" {
		dst.Task = src.Task
	}
	if src.State != "" {
		dst.Status = src.State
	}
	if src.Status != "" {
		dst.Status = src.Status
	}
	if src.Model != "" {
		dst.Model = src.Model
	}
	if src.Thinking != "" {
		dst.Thinking = src.Thinking
	}
	if src.ToolCount > 0 {
		dst.ToolCount = src.ToolCount
	}
	if src.Tokens > 0 {
		dst.Tokens = src.Tokens
	}
	if src.DurationMs > 0 {
		dst.DurationMs = src.DurationMs
	}
	if len(src.RecentTools) > 0 {
		dst.RecentTools = src.RecentTools
	}
	if len(src.RecentOutput) > 0 {
		dst.RecentOutput = src.RecentOutput
	}
	if src.Usage != nil {
		dst.Usage = src.Usage
	}
	if src.Output != "" {
		dst.Output = src.Output
	}
	if src.Error != "" {
		dst.Error = src.Error
	}
	if src.ExitCode != nil {
		dst.ExitCode = src.ExitCode
	}
	if src.ChildID != "" {
		dst.ChildID = src.ChildID
	}
	if src.Progress != nil {
		mergeSubagentChild(dst, *src.Progress)
	}
}

// finishSubagentCall merges the final result and settles every child's
// status.
func (tc *toolCall) finishSubagentCall(raw json.RawMessage) {
	tc.applySubagentUpdate(raw)
	for i := range tc.subagents {
		c := &tc.subagents[i]
		if c.ExitCode != nil && *c.ExitCode != 0 {
			c.Status = "failed"
			continue
		}
		if c.Error != "" || tc.err {
			c.Status = "failed"
			continue
		}
		switch c.Status {
		case "completed", "complete", "failed", "error", "cancelled":
		default:
			c.Status = "completed"
		}
	}
}

// childThinking is the thinking tier a child ran with, from the update or
// from the model suffix pi-subagents reports (provider/model:level).
func childThinking(c subagentChild) string {
	if c.Thinking != "" {
		return c.Thinking
	}
	if i := strings.LastIndexByte(c.Model, ':'); i >= 0 && i+1 < len(c.Model) {
		return c.Model[i+1:]
	}
	return ""
}

// childTokens is the token volume shown for a child: live progress tokens
// when present, otherwise the final usage total.
func childTokens(c subagentChild) int {
	if c.Tokens > 0 {
		return c.Tokens
	}
	if c.Usage != nil {
		return c.Usage.Input + c.Usage.Output + c.Usage.CacheRead + c.Usage.CacheWrite
	}
	return 0
}

// subagentElapsed is a child's duration in milliseconds, falling back to the
// parent tool call's own clock while the child has not reported one.
func subagentElapsed(c subagentChild, tc toolCall) int64 {
	if c.DurationMs > 0 {
		return c.DurationMs
	}
	if !tc.started.IsZero() {
		end := tc.ended
		if end.IsZero() {
			end = timeNow()
		}
		if d := end.Sub(tc.started); d > 0 {
			return d.Milliseconds()
		}
	}
	return 0
}

// subagentDigest is the compact live line for a subagent call inside a
// collapsed tool group.
func (tc toolCall) subagentDigest() string {
	if len(tc.subagents) == 0 {
		if tc.subagentMode != "" && tc.subagentMode != "single" {
			return "子代理：" + subagentModeLabel(tc.subagentMode)
		}
		return "子代理"
	}
	if len(tc.subagents) == 1 {
		c := tc.subagents[0]
		label := c.Agent
		if label == "" {
			label = "子代理"
		}
		if think := childThinking(c); think != "" {
			label += "（" + levelName(think) + "）"
		}
		parts := []string{label}
		if task := oneLine(c.Task); task != "" {
			parts = append(parts, truncate(task, 36))
		}
		if status := c.Status; status != "" && status != "completed" && status != "complete" && status != "queued" {
			parts = append(parts, subagentStatusLabel(status))
		}
		if c.ToolCount > 0 {
			parts = append(parts, fmt.Sprintf("%d 个工具", c.ToolCount))
		}
		if tok := childTokens(c); tok > 0 {
			parts = append(parts, formatTokens(tok))
		}
		if ms := subagentElapsed(c, tc); ms > 0 {
			parts = append(parts, formatElapsedMs(ms))
		}
		return strings.Join(parts, " · ")
	}
	counts := map[string]int{}
	var order []string
	running, done, failed := 0, 0, 0
	tokens := 0
	var maxMs int64
	for _, c := range tc.subagents {
		name := c.Agent
		if name == "" {
			name = "subagent"
		}
		if counts[name] == 0 {
			order = append(order, name)
		}
		counts[name]++
		switch c.Status {
		case "running", "queued", "started":
			running++
		case "failed", "error":
			failed++
		default:
			done++
		}
		tokens += childTokens(c)
		if ms := subagentElapsed(c, tc); ms > maxMs {
			maxMs = ms
		}
	}
	var parts []string
	if len(order) == 1 {
		parts = append(parts, fmt.Sprintf("%s × %d", order[0], len(tc.subagents)))
	} else {
		for _, name := range order {
			parts = append(parts, fmt.Sprintf("%s × %d", name, counts[name]))
		}
	}
	if running > 0 {
		parts = append(parts, fmt.Sprintf("%d 个运行中", running))
	}
	if done > 0 {
		parts = append(parts, fmt.Sprintf("%d 个已完成", done))
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d 个失败", failed))
	}
	if tokens > 0 {
		parts = append(parts, formatTokens(tokens))
	}
	if maxMs > 0 {
		parts = append(parts, formatElapsedMs(maxMs))
	}
	return strings.Join(parts, " · ")
}

var codemodeToolCall = regexp.MustCompile(`tools\.([A-Za-z_][A-Za-z0-9_]*)`)

// codemodeHint names the tools a codemode script calls, or its first
// meaningful line when it calls none through `tools.*`.
func codemodeHint(code string) string {
	seen := map[string]bool{}
	var names []string
	for _, m := range codemodeToolCall.FindAllStringSubmatch(code, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			names = append(names, m[1])
		}
	}
	if len(names) > 0 {
		return "工具：" + strings.Join(names, "、")
	}
	for _, line := range strings.Split(code, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		return truncate(oneLine(line), 60)
	}
	return truncate(oneLine(code), 60)
}

// toolOp is one actual operation inside a tool call: a direct tool or a
// nested tool invoked by a codemode script. It feeds the Amp-style summary
// (commands, explored files/media, searches, changed files, other tools).
type toolOp struct {
	name    string
	path    string
	added   int
	removed int
	diff    bool
}

// editArgs is the subset of edit arguments the summary needs; both Pi's
// multi-edit shape and the common single old/new aliases are accepted.
type editArgs struct {
	Path      string     `json:"path"`
	FilePath  string     `json:"file_path"`
	File      string     `json:"file"`
	OldText   *string    `json:"oldText"`
	NewText   *string    `json:"newText"`
	OldString *string    `json:"old_string"`
	NewString *string    `json:"new_string"`
	OldStr    *string    `json:"old_str"`
	NewStr    *string    `json:"new_str"`
	Edits     []editPair `json:"edits"`
}

type editPair struct {
	OldText   *string `json:"oldText"`
	NewText   *string `json:"newText"`
	OldString *string `json:"old_string"`
	NewString *string `json:"new_string"`
	OldStr    *string `json:"old_str"`
	NewStr    *string `json:"new_str"`
}

func derefString(p *string) (string, bool) {
	if p == nil {
		return "", false
	}
	return *p, true
}

func pairTexts(p editPair) (old, new string, hasOld, hasNew bool) {
	for _, cand := range []struct {
		old *string
		new *string
	}{
		{p.OldText, p.NewText},
		{p.OldString, p.NewString},
		{p.OldStr, p.NewStr},
	} {
		o, okO := derefString(cand.old)
		n, okN := derefString(cand.new)
		if okO || okN {
			return o, n, okO, okN
		}
	}
	return "", "", false, false
}

func countTextLines(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

func splitTextLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// diffLineCounts returns added and removed line counts between old and new.
// Small snippets use an LCS so unchanged lines are not counted as changes;
// very large inputs fall back to whole-block counts.
func diffLineCounts(old, new string) (added, removed int) {
	a, b := splitTextLines(old), splitTextLines(new)
	if len(a) == 0 {
		return len(b), 0
	}
	if len(b) == 0 {
		return 0, len(a)
	}
	if len(a)*len(b) > 1_000_000 {
		return len(b), len(a)
	}
	prev := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else if prev[j] > cur[j-1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j-1]
			}
		}
		prev = cur
	}
	lcs := prev[len(b)]
	return len(b) - lcs, len(a) - lcs
}

func isMediaPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tif", ".tiff", ".heic", ".heif", ".svg",
		".mp4", ".mov", ".webm", ".m4v", ".mp3", ".wav", ".m4a", ".aac", ".ogg", ".flac":
		return true
	}
	return false
}

func isSearchTool(name string) bool {
	switch name {
	case "grep", "search", "find", "web_search", "websearch":
		return true
	}
	return false
}

// opsFromToolArgs returns the operations a newly started tool call performs.
// A codemode script is parsed up front; its nested tool events may refine it
// live with exact JSON arguments.
func opsFromToolArgs(name string, raw json.RawMessage) []toolOp {
	if name == "codemode" {
		var args struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(raw, &args) == nil {
			return codemodeOps(args.Code)
		}
		return nil
	}
	return []toolOp{opFromArgsJSON(name, raw)}
}

// opFromArgsJSON builds the summary operation for a direct tool call or a
// nested codemode tool call whose arguments Pi sent as JSON.
func opFromArgsJSON(name string, raw json.RawMessage) toolOp {
	op := toolOp{name: name}
	if len(raw) == 0 {
		return op
	}
	var args editArgs
	var extra struct {
		Content *string `json:"content"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return op
	}
	if json.Unmarshal(raw, &extra) != nil {
		return op
	}
	op.path = args.Path
	if op.path == "" {
		op.path = args.FilePath
	}
	if op.path == "" {
		op.path = args.File
	}
	switch name {
	case "write":
		if content, ok := derefString(extra.Content); ok {
			op.added = countTextLines(content)
			op.diff = true
		}
	case "edit":
		pairs := args.Edits
		if len(pairs) == 0 {
			pairs = []editPair{{OldText: args.OldText, NewText: args.NewText, OldString: args.OldString, NewString: args.NewString, OldStr: args.OldStr, NewStr: args.NewStr}}
		}
		for _, pair := range pairs {
			old, new, hasOld, hasNew := pairTexts(pair)
			if !hasOld && !hasNew {
				continue
			}
			add, rem := diffLineCounts(old, new)
			op.added += add
			op.removed += rem
			op.diff = true
		}
	}
	return op
}

// The codemode scanner below reads codemode scripts in restored history,
// where only the script text is available (not the nested tool events or
// their results). It understands string literals, const assignments and
// tools.<name>({...}) calls well enough to summarize what ran.

func skipJSSpaces(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	return i
}

func skipJSComment(s string, i int) (int, bool) {
	if i+1 >= len(s) || s[i] != '/' {
		return i, false
	}
	switch s[i+1] {
	case '/':
		i += 2
		for i < len(s) && s[i] != '\n' {
			i++
		}
		return i, true
	case '*':
		i += 2
		for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
			i++
		}
		if i+1 < len(s) {
			i += 2
		}
		return i, true
	}
	return i, false
}

func isJSQuote(c byte) bool { return c == '"' || c == '\'' || c == '`' }

func skipJSQuoted(s string, i int) (int, string, bool) {
	quote := s[i]
	var b strings.Builder
	i++
	for i < len(s) {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '\\', '"', '\'', '`':
				b.WriteByte(s[i])
			default:
				b.WriteByte(s[i])
			}
			i++
			continue
		}
		if c == quote {
			return i + 1, b.String(), true
		}
		b.WriteByte(c)
		i++
	}
	return i, b.String(), false
}

func isJSIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isJSIdentPart(c byte) bool {
	return isJSIdentStart(c) || (c >= '0' && c <= '9')
}

func readJSIdent(s string, i int) (string, int) {
	if i >= len(s) || !isJSIdentStart(s[i]) {
		return "", i
	}
	start := i
	i++
	for i < len(s) && isJSIdentPart(s[i]) {
		i++
	}
	return s[start:i], i
}

// collectJSStringVars gathers simple const/let/var string assignments so
// shorthand arguments such as {path, oldText, newText} can be resolved.
func collectJSStringVars(src string) map[string]string {
	vars := map[string]string{}
	for i := 0; i < len(src); {
		if next, ok := skipJSComment(src, i); ok {
			i = next
			continue
		}
		c := src[i]
		if isJSQuote(c) {
			next, _, _ := skipJSQuoted(src, i)
			i = next
			continue
		}
		if !isJSIdentStart(c) {
			i++
			continue
		}
		word, next := readJSIdent(src, i)
		i = next
		if word != "const" && word != "let" && word != "var" {
			continue
		}
		i = skipJSSpaces(src, i)
		name, j := readJSIdent(src, i)
		if name == "" {
			continue
		}
		j = skipJSSpaces(src, j)
		if j >= len(src) || src[j] != '=' || (j+1 < len(src) && src[j+1] == '=') {
			continue
		}
		j = skipJSSpaces(src, j+1)
		if j < len(src) && isJSQuote(src[j]) {
			end, val, ok := skipJSQuoted(src, j)
			if ok {
				vars[name] = val
			}
			i = end
		}
	}
	return vars
}

type jsToolCall struct {
	name string
	args string
}

func findJSBalanced(src string, i int, open, close byte) int {
	depth := 0
	for i < len(src) {
		if next, ok := skipJSComment(src, i); ok {
			i = next
			continue
		}
		c := src[i]
		if isJSQuote(c) {
			next, _, _ := skipJSQuoted(src, i)
			i = next
			continue
		}
		if c == open {
			depth++
		} else if c == close {
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

// findJSToolCalls lists tools.<name>({...}) invocations outside strings and
// comments, returning the argument text of each call.
func findJSToolCalls(src string) []jsToolCall {
	var calls []jsToolCall
	for i := 0; i < len(src); {
		if next, ok := skipJSComment(src, i); ok {
			i = next
			continue
		}
		c := src[i]
		if isJSQuote(c) {
			next, _, _ := skipJSQuoted(src, i)
			i = next
			continue
		}
		if !isJSIdentStart(c) {
			i++
			continue
		}
		prev := i - 1
		word, next := readJSIdent(src, i)
		i = next
		if word != "tools" || (prev >= 0 && (src[prev] == '.' || isJSIdentPart(src[prev]))) {
			continue
		}
		after := skipJSSpaces(src, i)
		if after >= len(src) || src[after] != '.' {
			continue
		}
		name, j := readJSIdent(src, skipJSSpaces(src, after+1))
		if name == "" {
			continue
		}
		j = skipJSSpaces(src, j)
		if j >= len(src) || src[j] != '(' {
			continue
		}
		argStart := skipJSSpaces(src, j+1)
		var args string
		if argStart < len(src) && src[argStart] == '{' {
			if end := findJSBalanced(src, argStart, '{', '}'); end > argStart {
				args = src[argStart+1 : end]
				i = end + 1
			}
		} else {
			if end := findJSBalanced(src, j, '(', ')'); end > j {
				args = src[argStart:end]
				i = end + 1
			}
		}
		// Empty arguments like tools.bash({}) have argStart pointing at '}';
		// args stays empty.
		if argStart < len(src) && src[argStart] == '{' && args == "" {
			if end := findJSBalanced(src, argStart, '{', '}'); end == argStart+1 {
				i = end + 1
			}
		}
		calls = append(calls, jsToolCall{name: name, args: args})
	}
	return calls
}

// scanJSProps finds property values at any nesting depth in a JS object
// literal, resolving shorthand identifiers through vars.
func scanJSProps(args string, vars map[string]string) map[string][]string {
	out := map[string][]string{}
	for i := 0; i < len(args); {
		if next, ok := skipJSComment(args, i); ok {
			i = next
			continue
		}
		c := args[i]
		if isJSQuote(c) {
			next, _, _ := skipJSQuoted(args, i)
			i = next
			continue
		}
		if !isJSIdentStart(c) {
			i++
			continue
		}
		word, next := readJSIdent(args, i)
		i = next
		switch word {
		case "path", "file_path", "file", "content", "oldText", "newText", "old_string", "new_string", "old_str", "new_str":
		default:
			continue
		}
		j := skipJSSpaces(args, i)
		val := ""
		has := false
		if j < len(args) && args[j] == ':' {
			k := skipJSSpaces(args, j+1)
			if k < len(args) && isJSQuote(args[k]) {
				end, v, ok := skipJSQuoted(args, k)
				val, has = v, ok
				i = end
			} else if k < len(args) && isJSIdentStart(args[k]) {
				id, end := readJSIdent(args, k)
				val = vars[id]
				has = val != ""
				i = end
			} else {
				i = j + 1
			}
		} else if j < len(args) && (args[j] == ',' || args[j] == '}' || args[j] == ']') {
			if v, ok := vars[word]; ok {
				val, has = v, true
			}
			i = j
		}
		if has {
			out[word] = append(out[word], val)
		}
	}
	return out
}

func propFirst(props map[string][]string, keys ...string) (val string, ok bool) {
	for _, key := range keys {
		if vals := props[key]; len(vals) > 0 {
			return vals[0], true
		}
	}
	return "", false
}

func propList(props map[string][]string, keys ...string) []string {
	for _, key := range keys {
		if vals := props[key]; len(vals) > 0 {
			return vals
		}
	}
	return nil
}

// codemodeOps reads a codemode script and returns the nested tools it calls,
// with paths and line changes where the script's literals or variables make
// them visible.
func codemodeOps(code string) []toolOp {
	if strings.TrimSpace(code) == "" {
		return nil
	}
	vars := collectJSStringVars(code)
	var ops []toolOp
	for _, call := range findJSToolCalls(code) {
		op := toolOp{name: call.name}
		props := scanJSProps(call.args, vars)
		if path, ok := propFirst(props, "path", "file_path", "file"); ok {
			op.path = path
		}
		switch call.name {
		case "write":
			if content, ok := propFirst(props, "content"); ok {
				op.added = countTextLines(content)
				op.diff = true
			}
		case "edit":
			olds := propList(props, "oldText", "old_string", "old_str")
			news := propList(props, "newText", "new_string", "new_str")
			for i := 0; i < len(olds) || i < len(news); i++ {
				old, new := "", ""
				if i < len(olds) {
					old = olds[i]
				}
				if i < len(news) {
					new = news[i]
				}
				add, rem := diffLineCounts(old, new)
				op.added += add
				op.removed += rem
				op.diff = true
			}
		}
		ops = append(ops, op)
	}
	return ops
}

// subagentStatusLabel turns subagent lifecycle states into display text.
func subagentStatusLabel(status string) string {
	switch status {
	case "running", "started":
		return "运行中"
	case "queued":
		return "排队中"
	case "completed", "complete":
		return "已完成"
	case "failed", "error":
		return "失败"
	case "cancelled":
		return "已取消"
	}
	return status
}

func allSubagentTools(tools []toolCall) bool {
	if len(tools) == 0 {
		return false
	}
	for _, t := range tools {
		if t.name != "subagent" {
			return false
		}
	}
	return true
}

// subagentGroupDigest keeps the live progress line for a subagent group,
// where it shows roles, tokens and elapsed time while the work runs.
func subagentGroupDigest(tools []toolCall, width int) string {
	limit := width - 2
	if limit < 8 {
		limit = 8
	}
	var parts []string
	for _, tc := range tools {
		if d := tc.subagentDigest(); d != "" {
			parts = append(parts, d)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return truncateDisplay(strings.Join(parts, " · "), limit)
}

// toolGroupTitle summarizes a group of consecutive tool calls the way Amp
// does: commands, explored files/media, searches, changed files with line
// counts, and remaining tools.
func toolGroupTitle(tools []toolCall) string {
	allSub := len(tools) > 0
	commands, searches, other := 0, 0, 0
	files := map[string]bool{}
	media := map[string]bool{}
	changed := map[string]bool{}
	added, removed := 0, 0
	diffKnown := false
	unknown := 0
	for _, tc := range tools {
		if tc.name != "subagent" {
			allSub = false
		}
		ops := tc.ops
		if len(ops) == 0 {
			switch tc.name {
			case "bash", "codemode":
				ops = []toolOp{{name: "bash"}}
			default:
				ops = []toolOp{{name: tc.name}}
			}
		}
		for _, op := range ops {
			switch {
			case op.name == "bash":
				commands++
			case op.name == "read":
				unknown++
				if op.path == "" {
					files[fmt.Sprintf("?%d", unknown)] = true
				} else if isMediaPath(op.path) {
					media[op.path] = true
				} else {
					files[op.path] = true
				}
			case op.name == "edit" || op.name == "write":
				unknown++
				path := op.path
				if path == "" {
					path = fmt.Sprintf("?%d", unknown)
				}
				changed[path] = true
				added += op.added
				removed += op.removed
				if op.diff {
					diffKnown = true
				}
			case isSearchTool(op.name):
				searches++
			default:
				other++
			}
		}
	}
	if allSub {
		n := 0
		for _, t := range tools {
			if len(t.subagents) > 0 {
				n += len(t.subagents)
			} else {
				n++
			}
		}
		if n == 1 {
			return "委派了 1 个子代理"
		}
		return fmt.Sprintf("委派了 %d 个子代理", n)
	}
	var parts []string
	if commands > 0 {
		parts = append(parts, fmt.Sprintf("运行了 %d 个命令", commands))
	}
	if len(files)+len(media) > 0 {
		var ep []string
		if len(files) > 0 {
			ep = append(ep, fmt.Sprintf("%d 个文件", len(files)))
		}
		if len(media) > 0 {
			ep = append(ep, fmt.Sprintf("%d 个媒体文件", len(media)))
		}
		parts = append(parts, "查看了 "+strings.Join(ep, "、"))
	}
	if searches > 0 {
		parts = append(parts, fmt.Sprintf("搜索了 %d 次", searches))
	}
	if len(changed) > 0 {
		s := fmt.Sprintf("修改了 %d 个文件", len(changed))
		if diffKnown || added > 0 || removed > 0 {
			s += fmt.Sprintf("（+%d -%d）", added, removed)
		}
		parts = append(parts, s)
	}
	if other > 0 {
		parts = append(parts, fmt.Sprintf("调用了 %d 个工具", other))
	}
	if len(parts) == 0 {
		if len(tools) == 1 {
			return "调用了 1 个工具"
		}
		return fmt.Sprintf("调用了 %d 个工具", len(tools))
	}
	return strings.Join(parts, "，")
}

// truncateDisplay cuts s to at most width terminal cells.
func truncateDisplay(s string, width int) string {
	if width <= 0 || sweet.DisplayWidth(s) <= width {
		return s
	}
	if width <= 1 {
		return "…"
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		w := sweet.RuneWidth(r)
		if used+w > width-1 {
			break
		}
		b.WriteRune(r)
		used += w
	}
	return b.String() + "…"
}

func formatElapsedMs(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	if ms < 60_000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000)
	}
	total := int((ms + 500) / 1000)
	return fmt.Sprintf("%dm%02ds", total/60, total%60)
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

// renderExpanded renders one tool call for the expanded tool group. Subagent
// calls open up into one line per child so the expanded view shows which
// roles ran, with what thinking tier, and what they returned.
func (tc toolCall) renderExpanded(width int) []sweet.Line {
	if tc.name != "subagent" || len(tc.subagents) == 0 {
		spans := []sweet.Span{{Text: "  ● ", Style: "2"}, {Text: tc.name, Style: "1"}}
		if tc.args != "" {
			spans = append(spans, sweet.Span{Text: " " + tc.args})
		}
		out := sweet.WrapSpans(spans, nil, []sweet.Span{{Text: "    "}}, width)
		if tc.err {
			out = append(out, sweet.Line{{Text: "    ✗ ", Style: "31"}, {Text: tc.name, Style: "31"}})
		}
		return out
	}
	marker, style := "●", "2"
	if !tc.running {
		marker, style = "✓", "32"
		if tc.err {
			marker, style = "✗", "31"
		}
	}
	head := []sweet.Span{{Text: "  " + marker + " ", Style: style}, {Text: "子代理", Style: "1"}}
	if tc.args != "" {
		head = append(head, sweet.Span{Text: " " + tc.args})
	}
	out := sweet.WrapSpans(head, nil, []sweet.Span{{Text: "    "}}, width)
	for _, c := range tc.subagents {
		agent := c.Agent
		if agent == "" {
			agent = "子代理"
		}
		line := []sweet.Span{{Text: "    ● ", Style: "2"}, {Text: agent, Style: "1"}}
		if think := childThinking(c); think != "" {
			line = append(line, sweet.Span{Text: "（" + levelName(think) + "）", Style: "2"})
		}
		var stats []string
		if status := c.Status; status != "" && status != "completed" && status != "complete" && status != "queued" {
			stats = append(stats, subagentStatusLabel(status))
		}
		if c.ToolCount > 0 {
			stats = append(stats, fmt.Sprintf("%d 个工具", c.ToolCount))
		}
		if tok := childTokens(c); tok > 0 {
			stats = append(stats, formatTokens(tok))
		}
		if ms := subagentElapsed(c, tc); ms > 0 {
			stats = append(stats, formatElapsedMs(ms))
		}
		if len(stats) > 0 {
			line = append(line, sweet.Span{Text: " · " + strings.Join(stats, " · "), Style: "2"})
		}
		if task := oneLine(c.Task); task != "" {
			line = append(line, sweet.Span{Text: " — " + truncate(task, 70), Style: "2"})
		}
		out = append(out, sweet.WrapSpans(line, nil, []sweet.Span{{Text: "      "}}, width)...)
		if c.Error != "" {
			out = append(out, sweet.Line{{Text: "      ✗ ", Style: "31"}, {Text: truncate(oneLine(c.Error), 80), Style: "31"}})
		} else if text := firstLine(c.Output); text != "" {
			out = append(out, sweet.Line{{Text: "      → ", Style: "2"}, {Text: truncate(text, 90), Style: "2"}})
		}
	}
	return out
}
