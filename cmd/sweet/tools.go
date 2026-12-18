package main

import (
	"encoding/json"
	"fmt"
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
			return mode
		}
		return "subagent"
	case 1:
		c := children[0]
		label := c.Agent
		if label == "" {
			label = "subagent"
		}
		if task := oneLine(c.Task); task != "" {
			return label + ": " + truncate(task, 72)
		}
		return label
	default:
		counts := map[string]int{}
		var order []string
		for _, c := range children {
			name := c.Agent
			if name == "" {
				name = "subagent"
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
		return strings.Join(parts, ", ")
	}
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
			return "subagent: " + tc.subagentMode
		}
		return "subagent"
	}
	if len(tc.subagents) == 1 {
		c := tc.subagents[0]
		label := c.Agent
		if label == "" {
			label = "subagent"
		}
		if think := childThinking(c); think != "" {
			label += " (" + think + ")"
		}
		parts := []string{label}
		if task := oneLine(c.Task); task != "" {
			parts = append(parts, truncate(task, 36))
		}
		if status := c.Status; status != "" && status != "completed" && status != "complete" && status != "queued" {
			parts = append(parts, status)
		}
		if c.ToolCount > 0 {
			parts = append(parts, fmt.Sprintf("%d tools", c.ToolCount))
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
		parts = append(parts, fmt.Sprintf("%d running", running))
	}
	if done > 0 {
		parts = append(parts, fmt.Sprintf("%d done", done))
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", failed))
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
		return "tools: " + strings.Join(names, ", ")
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

// digest is the compact "what ran" phrase for one tool call.
func (tc toolCall) digest() string {
	if tc.name == "subagent" {
		return tc.subagentDigest()
	}
	switch tc.name {
	case "codemode":
		if len(tc.children) > 0 {
			return "codemode: " + strings.Join(uniqueStrings(tc.children), ", ")
		}
		if tc.args != "" {
			return "codemode: " + truncate(tc.args, 48)
		}
		return "codemode"
	case "bash":
		if tc.args != "" {
			return "bash: " + truncate(tc.args, 56)
		}
		return "bash"
	default:
		if tc.args != "" {
			return tc.name + ": " + truncate(tc.args, 44)
		}
		return tc.name
	}
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// toolGroupTitle names a group of consecutive tool calls by what they were.
func toolGroupTitle(tools []toolCall) string {
	allSub, allCmd := len(tools) > 0, len(tools) > 0
	for _, t := range tools {
		if t.name != "subagent" {
			allSub = false
		}
		if t.name != "bash" && t.name != "codemode" {
			allCmd = false
		}
	}
	switch {
	case allSub:
		n := 0
		for _, t := range tools {
			if len(t.subagents) > 0 {
				n += len(t.subagents)
			} else {
				n++
			}
		}
		if n == 1 {
			return "Delegated 1 subagent"
		}
		return fmt.Sprintf("Delegated %d subagents", n)
	case allCmd:
		if len(tools) == 1 {
			return "Ran 1 command"
		}
		return fmt.Sprintf("Ran %d commands", len(tools))
	default:
		if len(tools) == 1 {
			return "Ran 1 tool"
		}
		return fmt.Sprintf("Ran %d tools", len(tools))
	}
}

// toolGroupDigest is the dim second line under a collapsed tool group: what
// each call actually ran, fitted to the terminal width.
func toolGroupDigest(tools []toolCall, width int) string {
	limit := width - 2
	if limit < 8 {
		limit = 8
	}
	var b strings.Builder
	used := 0
	for _, tool := range tools {
		item := tool.digest()
		if item == "" {
			continue
		}
		sep := ""
		if b.Len() > 0 {
			sep = " · "
		}
		need := sweet.DisplayWidth(sep) + sweet.DisplayWidth(item)
		if b.Len() == 0 {
			if need > limit {
				b.WriteString(truncateDisplay(item, limit))
				break
			}
			b.WriteString(item)
			used += need
			continue
		}
		if used+need > limit {
			if used+sweet.DisplayWidth(" …") <= limit {
				b.WriteString(" …")
			}
			break
		}
		b.WriteString(sep)
		b.WriteString(item)
		used += need
	}
	return b.String()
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
	head := []sweet.Span{{Text: "  " + marker + " ", Style: style}, {Text: "subagent", Style: "1"}}
	if tc.args != "" {
		head = append(head, sweet.Span{Text: " " + tc.args})
	}
	out := sweet.WrapSpans(head, nil, []sweet.Span{{Text: "    "}}, width)
	for _, c := range tc.subagents {
		agent := c.Agent
		if agent == "" {
			agent = "subagent"
		}
		line := []sweet.Span{{Text: "    ● ", Style: "2"}, {Text: agent, Style: "1"}}
		if think := childThinking(c); think != "" {
			line = append(line, sweet.Span{Text: " (" + think + ")", Style: "2"})
		}
		var stats []string
		if status := c.Status; status != "" && status != "completed" && status != "complete" && status != "queued" {
			stats = append(stats, status)
		}
		if c.ToolCount > 0 {
			stats = append(stats, fmt.Sprintf("%d tools", c.ToolCount))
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
