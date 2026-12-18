package sweet

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// planDFakeProvider answers the first request with one codemode call that
// exercises Plan D's write/edit/read/bash tools, then answers with a final
// text. It records every request body so the test can inspect the prompt,
// tool declarations and tool result.
type planDFakeProvider struct {
	mu     sync.Mutex
	bodies []map[string]any
	srv    *httptest.Server
}

func newPlanDFakeProvider(t *testing.T, script string) *planDFakeProvider {
	t.Helper()
	f := &planDFakeProvider{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		n := len(f.bodies)
		f.mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		write := func(delta map[string]any, finish any) {
			chunk := map[string]any{
				"id": "chatcmpl-plan-d", "object": "chat.completion.chunk", "created": 1, "model": "deepseek-test",
				"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}},
			}
			data, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", data)
			if flusher != nil {
				flusher.Flush()
			}
		}
		if n == 1 {
			args, _ := json.Marshal(map[string]any{"code": script})
			write(map[string]any{
				"role": "assistant",
				"tool_calls": []map[string]any{{
					"index": 0, "id": "call_codemode_1", "type": "function",
					"function": map[string]any{"name": "codemode", "arguments": string(args)},
				}},
			}, nil)
			write(map[string]any{}, "tool_calls")
		} else {
			write(map[string]any{"role": "assistant", "content": "done"}, nil)
			write(map[string]any{}, "stop")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *planDFakeProvider) requests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.bodies...)
}

// runPlanDScript runs one codemode script in a real Pi with Plan D enabled and
// Sweet's codemode-only settings, returning every request the fake provider saw.
func runPlanDScript(t *testing.T, script string) []map[string]any {
	t.Helper()
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	workDir := t.TempDir()
	fake := newPlanDFakeProvider(t, script)
	agentDir := writeFakeAgentDir(t, fake.srv.URL)
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte(`{"codemode":{"mode":"only"},"defaultTools":["+codemode"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	// Plan D is the default: an unset/empty SWEET_PLAN_D keeps it enabled.
	t.Setenv("SWEET_PLAN_D", "")
	t.Setenv("SWEET_PLAN_VARIANT", "d")
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))

	args := append(HarnessArgs(), "--no-session")
	env := append(os.Environ(), "PI_CODING_AGENT_DIR="+agentDir)
	client, err := Start(Config{Pi: piPath, Args: args, Dir: workDir, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if resp, err := client.Call(ctx, map[string]any{"type": "set_model", "provider": "probe", "modelId": "deepseek-test"}); err != nil || !resp.Success {
		t.Fatalf("set_model: %v %+v", err, resp)
	}
	if resp, err := client.Prompt(ctx, "exercise Plan D tools"); err != nil || !resp.Success {
		t.Fatalf("prompt: %v %+v", err, resp)
	}
	for {
		select {
		case ev := <-client.Events():
			if ev.Type == "agent_settled" {
				return fake.requests()
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for agent_settled")
		}
	}
}

// TestPlanDBudgetCapsCommandTimeout: with a total time budget, a long command
// is capped to the time left before the final reserve, even if the caller asks
// for a larger timeout.
func TestPlanDBudgetCapsCommandTimeout(t *testing.T) {
	t.Setenv("SWEET_TIME_BUDGET_SEC", "2")
	t.Setenv("SWEET_BUDGET_RESERVE_FRACTION", "0.2")
	start := time.Now()
	reqs := runPlanDScript(t, `
const out = [];
try { const r = await tools.bash({command: "sleep 5", timeout: 30}); out.push("ok:" + r.output); }
catch (e) { out.push("err:" + String(e)); }
text(JSON.stringify(out));
`)
	elapsed := time.Since(start).Seconds()
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	if !strings.Contains(string(second), "timed out after") {
		t.Errorf("long command was not stopped by the time budget: %s", string(second)[:min(len(second), 1500)])
	}
	if elapsed > 6 {
		t.Errorf("budget-capped command took %.1fs, want well under the requested 30s", elapsed)
	}
}

// TestPlanDSetupBudgetBlocksFurtherInstalls: once installs/downloads exceed
// their shared setup budget, later setup commands are rejected while ordinary
// work can continue.
func TestPlanDSetupBudgetBlocksFurtherInstalls(t *testing.T) {
	t.Setenv("SWEET_TIME_BUDGET_SEC", "30")
	t.Setenv("SWEET_SETUP_BUDGET_FRACTION", "0.000001")
	reqs := runPlanDScript(t, `
const out = [];
for (let i = 0; i < 2; i++) {
  try { await tools.bash({command: "python3 -m pip install --help >/dev/null 2>&1 || true", timeout: 5}); out.push("ok:" + i); }
  catch (e) { out.push("err:" + i + ":" + String(e)); }
}
const r = await tools.bash({command: "echo still-works", timeout: 5});
out.push(r.output);
text(JSON.stringify(out));
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	if !strings.Contains(string(second), "Setup budget exhausted") {
		t.Errorf("second install was not blocked by the setup budget: %s", string(second)[:min(len(second), 1500)])
	}
	if !strings.Contains(string(second), "still-works") {
		t.Errorf("ordinary command did not run after the setup budget was exhausted: %s", string(second)[:min(len(second), 1500)])
	}
}

// TestPlanDSetupFailureCircuitBreaker: repeated failed install/download
// commands stop being retried even when the setup time budget is not reached.
func TestPlanDSetupFailureCircuitBreaker(t *testing.T) {
	t.Setenv("SWEET_TIME_BUDGET_SEC", "30")
	t.Setenv("SWEET_SETUP_BUDGET_FRACTION", "0.9")
	t.Setenv("SWEET_SETUP_MAX_FAILURES", "2")
	reqs := runPlanDScript(t, `
const out = [];
for (let i = 0; i < 3; i++) {
  try { const r = await tools.bash({command: "python3 -m pip install --no-such-option >/dev/null 2>&1 || false", timeout: 5}); out.push("res:" + i + ":" + r.exit_code); }
  catch (e) { out.push("err:" + i + ":" + String(e)); }
}
text(JSON.stringify(out));
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	if !strings.Contains(string(second), "Setup budget exhausted") {
		t.Errorf("third failing install was not blocked: %s", string(second)[:min(len(second), 1500)])
	}
}

// TestPlanDBashTimeoutKeepsBackgroundJob: a timeout stops the foreground
// command but leaves a background job alive, on macOS as well as Linux.
func TestPlanDBashTimeoutKeepsBackgroundJob(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "bg.pid")
	script := fmt.Sprintf(`
const out = [];
try { await tools.bash({command: "sleep 5 & echo $! > %s; sleep 5", timeout: 1}); } catch (e) { out.push("timeout"); }
const r = await tools.bash({command: "if kill -0 $(cat %s) 2>/dev/null; then echo alive; kill $(cat %s) 2>/dev/null || true; else echo dead; fi", timeout: 5});
out.push(r.output);
text(JSON.stringify(out));
`, pidFile, pidFile, pidFile)
	reqs := runPlanDScript(t, script)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	if !strings.Contains(string(second), "alive") {
		t.Errorf("background job did not survive the timeout: %s", string(second)[:min(len(second), 1500)])
	}
}

// TestPlanDExtensionToolsInCodemode runs Plan D in a real Pi with Sweet's
// codemode-only settings: the system prompt carries Plan D and Sweet's
// progress sections, and tools.write/edit/read/bash all work through codemode
// while bash keeps Pi's structured `{output, exit_code, ...}` result shape.
func TestPlanDExtensionToolsInCodemode(t *testing.T) {
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	workDir := t.TempDir()
	target := filepath.Join(workDir, "plan-d-test.txt")
	script := fmt.Sprintf(`
const w = await tools.write({path: %q, content: "hello world\n"});
const e = await tools.edit({path: %q, edits: [{oldText: "world", newText: "plan d"}]});
const r = await tools.read({path: %q});
const b = await tools.bash({command: "cat %s", timeout: 10});
text(JSON.stringify({w, e, r, bType: typeof b, bOutput: b.output, bExit: b.exit_code}));
`, target, target, target, target)

	fake := newPlanDFakeProvider(t, script)
	agentDir := writeFakeAgentDir(t, fake.srv.URL)
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte(`{"codemode":{"mode":"only"},"defaultTools":["+codemode"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_PLAN_D", "1")
	t.Setenv("SWEET_PLAN_VARIANT", "d")
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))

	args := append(HarnessArgs(), "--no-session")
	env := append(os.Environ(),
		"PI_CODING_AGENT_DIR="+agentDir,
		"SWEET_PLAN_D=1",
		"SWEET_HARNESS_DIR="+os.Getenv("SWEET_HARNESS_DIR"),
		"SWEET_OUTPUT_DIR="+os.Getenv("SWEET_OUTPUT_DIR"),
	)
	client, err := Start(Config{Pi: piPath, Args: args, Dir: workDir, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if resp, err := client.Call(ctx, map[string]any{"type": "set_model", "provider": "probe", "modelId": "deepseek-test"}); err != nil || !resp.Success {
		t.Fatalf("set_model: %v %+v", err, resp)
	}
	if resp, err := client.Prompt(ctx, "exercise Plan D tools"); err != nil || !resp.Success {
		t.Fatalf("prompt: %v %+v", err, resp)
	}
	for {
		select {
		case ev := <-client.Events():
			if ev.Type == "agent_settled" {
				goto settled
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for agent_settled")
		}
	}
settled:
	reqs := fake.requests()
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	sys := systemText(reqs[0])
	for _, want := range []string{"sweet_plan_d", "Plan D tool behavior", "sweet_progress", "Stopped after 300s"} {
		if !strings.Contains(sys, want) {
			t.Errorf("first request system prompt missing %q", want)
		}
	}
	if strings.Contains(sys, "Pi documentation (read only") {
		t.Log("Plan D keeps Pi's docs block; Sweet's structured prompt sections cannot remove base sections")
	}
	second, _ := json.Marshal(reqs[1])
	if !strings.Contains(string(second), "Progress check: you just received tool results") {
		t.Errorf("second request is missing the progress reminder after tool results: %s", string(second)[:min(len(second), 1500)])
	}
	if !strings.Contains(string(second), "bType") || !strings.Contains(string(second), "object") {
		t.Errorf("second request does not show codemode bash as an object: %s", string(second)[:min(len(second), 1500)])
	}
	for _, want := range []string{"Wrote", "Edited", "plan d", "hello world"} {
		if !strings.Contains(string(second), want) {
			t.Errorf("second request missing tool output %q", want)
		}
	}
}
