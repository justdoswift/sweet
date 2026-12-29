package sweet

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// systemPromptOf returns the text of the first (system) message of a request.
func systemPromptOf(req map[string]any) string {
	msgs, _ := req["messages"].([]any)
	if len(msgs) == 0 {
		return ""
	}
	first, _ := msgs[0].(map[string]any)
	if first["role"] != "system" {
		return ""
	}
	switch c := first["content"].(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, p := range c {
			if part, ok := p.(map[string]any); ok {
				if text, ok := part["text"].(string); ok {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func promptAndSettle(t *testing.T, client interface {
	Prompt(context.Context, string, ...Image) (Record, error)
	Events() <-chan Record
}, ctx context.Context, text string) {
	t.Helper()
	resp, err := client.Prompt(ctx, text)
	if err != nil || !resp.Success {
		t.Fatalf("prompt: %v %+v", err, resp)
	}
	for {
		select {
		case ev := <-client.Events():
			if ev.Type == "agent_settled" {
				return
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for agent_settled")
		}
	}
}

func findSessionFile(t *testing.T, agentDir string) string {
	t.Helper()
	var found string
	_ = filepath.Walk(filepath.Join(agentDir, "sessions"), func(path string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() && strings.HasSuffix(path, ".jsonl") {
			found = path
		}
		return nil
	})
	if found == "" {
		t.Fatal("no session file was written")
	}
	return found
}

// TestToolsSectionIsSortedByName: tools registered in reverse name order must
// still render alphabetically, so a registry-order flip cannot rewrite the
// <tools> section (and invalidate the cached prefix).
func TestToolsSectionIsSortedByName(t *testing.T) {
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))
	fake := newFakeImageProvider(t)
	agentDir := writeImageAgentDir(t, fake.srv.URL)
	extra := filepath.Join(t.TempDir(), "probe-tools.ts")
	src := `import { Type } from "typebox";
export default function (pi: any) {
	if (typeof pi?.registerTool !== "function") return;
	for (const name of ["zeta_probe", "alpha_probe"]) {
		pi.registerTool({
			name, label: name, description: name + " probe", promptSnippet: name + ": probe tool",
			parameters: Type.Object({}),
			async execute() { return { content: [{ type: "text", text: "ok" }], details: {} }; },
		});
	}
}
`
	if err := os.WriteFile(extra, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "PI_CODING_AGENT_DIR="+agentDir)
	args := append(HarnessArgs(), "--no-session", "-e", extra)
	client, err := Start(Config{Pi: piPath, Args: args, Dir: t.TempDir(), Env: env})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if resp, err := client.Call(ctx, map[string]any{"type": "set_model", "provider": "probe", "modelId": "deepseek-test"}); err != nil || !resp.Success {
		t.Fatalf("set_model: %v %+v", err, resp)
	}
	promptAndSettle(t, client, ctx, "hello")
	reqs := fake.requests()
	if len(reqs) == 0 {
		t.Fatal("no request reached the provider")
	}
	sys := systemPromptOf(reqs[0])
	m := regexp.MustCompile(`(?s)<tools>\n(.*?)\n</tools>`).FindStringSubmatch(sys)
	if m == nil {
		t.Fatalf("system prompt has no <tools> section: %.400s", sys)
	}
	var names []string
	for _, line := range strings.Split(m[1], "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "- ") {
			if i := strings.Index(line[2:], ":"); i > 0 {
				names = append(names, line[2:2+i])
			}
		}
	}
	if len(names) < 2 {
		t.Fatalf("too few tools listed: %v", names)
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] > names[i] {
			t.Fatalf("tools section is not sorted by name: %v", names)
		}
	}
	// alpha_probe is registered after zeta_probe, so it can only come first
	// through the stable sort.
	if names[0] != "alpha_probe" {
		t.Fatalf("alpha_probe should be first, got %v", names)
	}
}

// TestPromptSectionsAreFrozenInSession: changing AGENTS.md or a skill between
// runs must not rewrite project_context / skills when the session is resumed.
// SWEET_PROMPT_REFRESH=1 (/reload) must pick up the new content.
func TestPromptSectionsAreFrozenInSession(t *testing.T) {
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))
	fake := newFakeImageProvider(t)
	agentDir := writeImageAgentDir(t, fake.srv.URL)
	workDir := t.TempDir()
	writeAgents := func(text string) {
		if err := os.WriteFile(filepath.Join(workDir, "AGENTS.md"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSkill := func(desc string) {
		dir := filepath.Join(agentDir, "skills", "probe-skill")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		md := "---\nname: probe-skill\ndescription: " + desc + "\n---\nbody\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(md), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeAgents("AGENTS-SNAPSHOT-V1")
	writeSkill("SKILL-SNAPSHOT-V1")
	env := append(os.Environ(), "PI_CODING_AGENT_DIR="+agentDir)
	run := func(sessionFile string, extraEnv []string, prompt string) string {
		t.Helper()
		args := HarnessArgs()
		if sessionFile != "" {
			args = append(args, "--session", sessionFile)
		}
		client, err := Start(Config{Pi: piPath, Args: args, Dir: workDir, Env: append(append([]string(nil), env...), extraEnv...)})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if resp, err := client.Call(ctx, map[string]any{"type": "set_model", "provider": "probe", "modelId": "deepseek-test"}); err != nil || !resp.Success {
			t.Fatalf("set_model: %v %+v", err, resp)
		}
		promptAndSettle(t, client, ctx, prompt)
		reqs := fake.requests()
		if len(reqs) == 0 {
			t.Fatal("no request reached the provider")
		}
		return systemPromptOf(reqs[len(reqs)-1])
	}

	sys1 := run("", nil, "first")
	if !strings.Contains(sys1, "AGENTS-SNAPSHOT-V1") {
		t.Fatalf("first prompt missing AGENTS.md content: %.500s", sys1)
	}
	if !strings.Contains(sys1, "SKILL-SNAPSHOT-V1") {
		t.Fatalf("first prompt missing skill content: %.500s", sys1)
	}
	sessionFile := findSessionFile(t, agentDir)

	writeAgents("AGENTS-SNAPSHOT-V2")
	writeSkill("SKILL-SNAPSHOT-V2")
	sys2 := run(sessionFile, nil, "second")
	if !strings.Contains(sys2, "AGENTS-SNAPSHOT-V1") || strings.Contains(sys2, "AGENTS-SNAPSHOT-V2") {
		t.Fatalf("resumed session refreshed project_context instead of keeping the snapshot: %.600s", sys2)
	}
	if !strings.Contains(sys2, "SKILL-SNAPSHOT-V1") || strings.Contains(sys2, "SKILL-SNAPSHOT-V2") {
		t.Fatalf("resumed session refreshed skills instead of keeping the snapshot: %.600s", sys2)
	}
	data, _ := os.ReadFile(sessionFile)
	systems := 0
	for _, line := range strings.Split(string(data), "\n") {
		var e struct {
			Type    string `json:"type"`
			Message struct {
				Role string `json:"role"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &e) == nil && e.Type == "message" && e.Message.Role == "system" {
			systems++
		}
	}
	if systems != 1 {
		t.Fatalf("resume appended %d extra system prompt patches, want none", systems-1)
	}

	writeAgents("AGENTS-SNAPSHOT-V3")
	writeSkill("SKILL-SNAPSHOT-V3")
	sys3 := run(sessionFile, []string{"SWEET_PROMPT_REFRESH=1"}, "third")
	if !strings.Contains(sys3, "AGENTS-SNAPSHOT-V3") || strings.Contains(sys3, "AGENTS-SNAPSHOT-V1") {
		t.Fatalf("/reload did not refresh project_context: %.600s", sys3)
	}
	if !strings.Contains(sys3, "SKILL-SNAPSHOT-V3") || strings.Contains(sys3, "SKILL-SNAPSHOT-V1") {
		t.Fatalf("/reload did not refresh skills: %.600s", sys3)
	}
}
