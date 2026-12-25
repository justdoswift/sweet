package sweetharness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

var egoGuidelines = []string{
	"If a task involves operating a browser at all — opening or reading a page, clicking, filling a form, logging in, testing or inspecting a web app — use ego_browser (ego lite) unconditionally: no hesitation, no trying curl/wget/HTTP-fetch first, no other browser-automation route.",
	"Use ego_browser for any web browsing, page inspection, form filling, or web app testing; its script runs with ego-browser's own TaskSpace/Page API (createTaskSpace/useTaskSpace, task.page, page.goto/snapshot/click/fill), not Playwright.",
	"When using ego_browser, snapshot before acting on an unseen element, print the final snapshot last, and call task.finish({ keep: [] }) in a new round when the goal is done.",
	"Use only ego-browser APIs, never Playwright helpers (page.locator, getByRole, expect, route, context); pass inputs to page.evaluate as one JSON-serializable argument and return compact JSON/text. Use screenshots only for canvas/visual verification, not after every action.",
	"After the first snapshot, execute all predictable actions of the flow in one script using the selectors learned from it, and then stop once the result proves success; do not use one round per click or add extra verification rounds.",
}

func registerTools(e *sdk.Extension) {
	e.ToolWithGuidelines("ego_browser", egoBrowserDescription,
		sdk.Schema{
			"type": "object",
			"properties": map[string]any{
				"script": map[string]any{
					"type":        "string",
					"description": "JavaScript source for one ego-browser round (runs via `ego-browser nodejs -e`).",
				},
			},
			"required": []any{"script"},
		}, egoGuidelines,
		func(ctx sdk.Context, params map[string]any) (any, error) {
			script, _ := params["script"].(string)
			if strings.TrimSpace(script) == "" {
				return sdk.ToolResult{
					Content: "ego_browser: script is empty",
					Details: map[string]any{},
					IsError: true,
				}, nil
			}
			res, err := ctx.ExecWithOptions("ego-browser", []string{"nodejs", "-e", script}, sdk.ExecOptions{Timeout: 180000})
			if err != nil {
				return nil, err
			}
			text := res.Stdout
			if res.Stderr != "" {
				if text != "" {
					text += "\n"
				}
				text += "[stderr]\n" + res.Stderr
			}
			if res.Killed {
				text += "\n[ego-browser was stopped: timeout, abort, or output limit]"
			}
			if res.Stdout == "" && res.Stderr == "" {
				text = fmt.Sprintf("ego-browser exited with code %d and no output", res.ExitCode)
			}
			return sdk.ToolResult{
				Content: text,
				Details: map[string]any{"code": res.ExitCode, "killed": res.Killed},
				IsError: res.ExitCode != 0,
			}, nil
		})
	e.ToolPromptSnippet("ego_browser", "Run a JavaScript round in ego-browser (ego lite) — the default, go-to way to operate a browser")

	registerChecklist(e)
	registerSnapshot(e)
}

// ---- checklist ----

type checklistItem struct {
	Text   string `json:"text"`
	Status string `json:"status"`
}

const checklistExample = `tools.checklist({ todos: [{ text: "Read the code", status: "in_progress" }] })`

func validateChecklistArgs(params map[string]any) error {
	raw, ok := params["todos"]
	todos, isArr := raw.([]any)
	if !ok || raw == nil || !isArr {
		return fmt.Errorf("checklist: todos must be an array of { text, status }. Example: %s", checklistExample)
	}
	for i, item := range todos {
		m, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("checklist: todos[%d] must be an object { text, status }. Example: %s", i, checklistExample)
		}
		text, _ := m["text"].(string)
		if !ok || strings.TrimSpace(text) == "" {
			return fmt.Errorf("checklist: todos[%d].text must be a non-empty string. Example: %s", i, checklistExample)
		}
		st, exists := m["status"]
		if !exists || st == nil || st == "" {
			return fmt.Errorf("checklist: todos[%d].status is required; allowed values: pending | in_progress | completed. Example: %s", i, checklistExample)
		}
		status, ok := st.(string)
		if !ok || (status != "pending" && status != "in_progress" && status != "completed") {
			b, _ := json.Marshal(st)
			return fmt.Errorf("checklist: todos[%d].status %s is invalid; allowed values: pending | in_progress | completed. Example: %s", i, string(b), checklistExample)
		}
	}
	return nil
}

func normalizeChecklist(params map[string]any) []checklistItem {
	todos, _ := params["todos"].([]any)
	out := []checklistItem{}
	for _, raw := range todos {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		text, _ := m["text"].(string)
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		status := "pending"
		if s, _ := m["status"].(string); s == "completed" || s == "in_progress" {
			status = s
		}
		out = append(out, checklistItem{Text: text, Status: status})
		if len(out) >= 100 {
			break
		}
	}
	return out
}

func checklistSummary(todos []checklistItem) string {
	if len(todos) == 0 {
		return "Checklist cleared."
	}
	done := 0
	lines := make([]string, 0, len(todos))
	for i, t := range todos {
		mark := "[ ]"
		if t.Status == "completed" {
			mark = "[x]"
			done++
		} else if t.Status == "in_progress" {
			mark = "[>]"
		}
		lines = append(lines, fmt.Sprintf("%s %d. %s", mark, i+1, t.Text))
	}
	return fmt.Sprintf("Checklist %d/%d completed.\n%s", done, len(todos), strings.Join(lines, "\n"))
}

func registerChecklist(e *sdk.Extension) {
	schema := sdk.Schema{
		"type": "object",
		"properties": map[string]any{
			"todos": map[string]any{
				"type":        "array",
				"description": "The complete ordered checklist. Every call replaces the previous list; pass [] to clear it.",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"text":   map[string]any{"type": "string", "description": "Short imperative description of one step"},
						"status": map[string]any{"type": "string", "enum": []any{"pending", "in_progress", "completed"}},
					},
					"required": []any{"text", "status"},
				},
			},
		},
		"required": []any{"todos"},
	}
	e.ToolWithPrepareArguments("checklist", checklistDescription, schema,
		func(params map[string]any) (map[string]any, error) {
			if err := validateChecklistArgs(params); err != nil {
				return nil, sdk.NewToolError(err.Error())
			}
			return params, nil
		},
		func(_ sdk.Context, params map[string]any) (any, error) {
			if err := validateChecklistArgs(params); err != nil {
				return nil, sdk.NewToolError(err.Error())
			}
			todos := normalizeChecklist(params)
			return sdk.ToolResult{
				Content: checklistSummary(todos),
				Details: map[string]any{"todos": todos},
			}, nil
		})
}

// ---- workspace_snapshot ----

type recentFile struct {
	p string
	m time.Time
	s int64
}

func execRead(ctx sdk.Context, name string, args ...string) string {
	maxBuf := float64(2 * 1024 * 1024)
	res, err := ctx.ExecWithOptions(name, args, sdk.ExecOptions{Timeout: 4000, MaxBuffer: &maxBuf})
	if err != nil || res == nil {
		return ""
	}
	return strings.TrimSpace(res.Stdout)
}

func listRecentFiles(root string, out *[]recentFile, depth int) {
	if root == "" || depth > 4 {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		p := filepath.Join(root, e.Name())
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if info.IsDir() {
			listRecentFiles(p, out, depth+1)
			continue
		}
		if !info.Mode().IsRegular() || info.Size() <= 0 {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".jsonl" || ext == ".log" || ext == ".txt" {
			*out = append(*out, recentFile{p: p, m: info.ModTime(), s: info.Size()})
		}
	}
}

func jsStr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%v", x)
	default:
		return fmt.Sprintf("%v", x)
	}
}

func collapseSpaces(s string) string {
	return wsRe.ReplaceAllString(s, " ")
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

func summarizeJsonl(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return filepath.Base(path) + " (unreadable)"
	}
	if info.Size() > 32*1024*1024 {
		return filepath.Base(path) + " (too large to summarize)"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return filepath.Base(path) + " (unreadable)"
	}
	rawLines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	var lines []string
	for _, l := range rawLines {
		if l != "" {
			lines = append(lines, l)
		}
	}
	types := map[string]int{}
	var typeOrder []string
	firstTs, lastTs := "", ""
	var compactions, lastEntries []string
	for i, line := range lines {
		var o map[string]any
		if err := json.Unmarshal([]byte(line), &o); err != nil {
			continue
		}
		t := jsStr(o["type"])
		if t == "" {
			if ev, ok := o["event"].(map[string]any); ok {
				t = jsStr(ev["type"])
			}
		}
		if t == "" {
			t = "?"
		}
		if _, seen := types[t]; !seen {
			typeOrder = append(typeOrder, t)
		}
		types[t]++
		ts := jsStr(o["timestamp"])
		if ts == "" {
			ts = jsStr(o["time"])
		}
		if ts != "" {
			if firstTs == "" {
				firstTs = ts
			}
			lastTs = ts
		}
		if t == "compaction" {
			tb := jsStr(o["tokensBefore"])
			if tb == "" {
				tb = "?"
			}
			compactions = append(compactions, ts+" tokensBefore="+tb)
		}
		if i >= len(lines)-4 {
			m, _ := o["message"].(map[string]any)
			txt := ""
			if m != nil {
				if content, ok := m["content"].([]any); ok {
					for _, c := range content {
						if cm, ok := c.(map[string]any); ok {
							if ct, _ := cm["type"].(string); ct == "text" {
								if s, ok := cm["text"].(string); ok && s != "" {
									txt = truncateRunes(s, 80)
									break
								}
							}
						}
					}
				}
			}
			role, _ := m["role"].(string)
			entry := t
			if role != "" {
				entry += ":" + role
			}
			if txt != "" {
				entry += " " + collapseSpaces(txt)
			}
			lastEntries = append(lastEntries, entry)
		}
	}
	top := make([]string, 0, len(types))
	for _, k := range typeOrder {
		top = append(top, fmt.Sprintf("%s=%d", k, types[k]))
	}
	sort.SliceStable(top, func(i, j int) bool {
		ki := strings.SplitN(top[i], "=", 2)[0]
		kj := strings.SplitN(top[j], "=", 2)[0]
		return types[ki] > types[kj]
	})
	if len(top) > 7 {
		top = top[:7]
	}
	out := []string{
		fmt.Sprintf("%s  %dKB  entries=%d", filepath.Base(path), int64(float64(info.Size())/1024+0.5), len(lines)),
	}
	if firstTs != "" {
		out = append(out, "  time="+firstTs+" .. "+lastTs)
	}
	out = append(out, "  types: "+strings.Join(top, ", "))
	if len(compactions) > 0 {
		c := compactions
		if len(c) > 4 {
			c = c[len(c)-4:]
		}
		out = append(out, "  compactions: "+strings.Join(c, " | "))
	}
	if len(lastEntries) > 0 {
		out = append(out, "  tail: "+strings.Join(lastEntries, " || "))
	}
	return strings.Join(out, "\n")
}

func snapshotText(ctx sdk.Context) string {
	cwd := ctx.Cwd()
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	var parts []string
	parts = append(parts, "cwd: "+cwd)
	branch := execRead(ctx, "git", "branch", "--show-current")
	status := execRead(ctx, "git", "status", "--short")
	log := execRead(ctx, "git", "log", "--oneline", "-5")
	if branch == "" {
		branch = "(detached)"
	}
	if status == "" {
		status = "(clean)"
	}
	if log == "" {
		log = "(none)"
	}
	parts = append(parts, "git branch: "+branch)
	parts = append(parts, "git status:\n"+status)
	parts = append(parts, "recent commits:\n"+log)
	var topNames []string
	if entries, err := os.ReadDir(cwd); err == nil {
		for _, e := range entries {
			n := e.Name()
			if strings.HasPrefix(n, ".") && n != ".gitignore" {
				continue
			}
			topNames = append(topNames, n)
			if len(topNames) >= 40 {
				break
			}
		}
	}
	parts = append(parts, "top-level: "+strings.Join(topNames, ", "))
	var recent []recentFile
	home, _ := os.UserHomeDir()
	var roots []string
	if d := os.Getenv("SWEET_LOG_DIR"); d != "" {
		roots = append(roots, d)
	}
	if home != "" {
		roots = append(roots, filepath.Join(home, ".local", "share", "sweet", "logs"))
		roots = append(roots, filepath.Join(home, ".pi", "agent", "sessions"))
		roots = append(roots, filepath.Join(home, ".pig", "agent", "sessions"))
	}
	for _, r := range roots {
		listRecentFiles(r, &recent, 0)
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].m.After(recent[j].m) })
	parts = append(parts, "\nrecent log/session files (HOME data):")
	if len(recent) == 0 {
		parts = append(parts, "(none found)")
	}
	for i, f := range recent {
		if i >= 5 {
			break
		}
		parts = append(parts, "- "+f.p)
		sub := strings.Split(summarizeJsonl(f.p), "\n")
		for _, l := range sub {
			parts = append(parts, "    "+l)
		}
	}
	out := strings.Join(parts, "\n")
	if utf8.RuneCountInString(out) > 7000 {
		r := []rune(out)
		out = string(r[:7000]) + "\n[snapshot truncated; query specific files if needed]"
	}
	return out
}

func registerSnapshot(e *sdk.Extension) {
	e.ToolWithGuidelines("workspace_snapshot", snapshotDescription,
		sdk.Schema{
			"type":       "object",
			"properties": map[string]any{},
		}, []string{snapshotGuideline},
		func(ctx sdk.Context, _ map[string]any) (any, error) {
			return sdk.ToolResult{
				Content: snapshotText(ctx),
				Details: map[string]any{},
			}, nil
		})
	e.ToolPromptSnippet("workspace_snapshot", snapshotSnippet)
}
