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

// loopFakeProvider repeats the same codemode script for every request until
// the model has seen the loop guard, then answers.
type loopFakeProvider struct {
	mu     sync.Mutex
	bodies []map[string]any
	srv    *httptest.Server
}

func newLoopFakeProvider(t *testing.T, script string, maxRepeats int) *loopFakeProvider {
	t.Helper()
	f := &loopFakeProvider{}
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
				"id": "chatcmpl-loop-guard", "object": "chat.completion.chunk", "created": 1, "model": "deepseek-test",
				"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}},
			}
			data, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", data)
			if flusher != nil {
				flusher.Flush()
			}
		}
		if n <= maxRepeats {
			args, _ := json.Marshal(map[string]any{"code": script})
			write(map[string]any{
				"role": "assistant",
				"tool_calls": []map[string]any{{
					"index": 0, "id": fmt.Sprintf("call_loop_%d", n), "type": "function",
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

func runLoopGuardScript(t *testing.T, script string, repeats int) []map[string]any {
	t.Helper()
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	workDir := t.TempDir()
	fake := newLoopFakeProvider(t, script, repeats)
	agentDir := writeFakeAgentDir(t, fake.srv.URL)
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte(`{"codemode":{"mode":"only"},"defaultTools":["+codemode"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))

	args := append(HarnessArgs(), "--no-session")
	env := append(os.Environ(), "PI_CODING_AGENT_DIR="+agentDir)
	client, err := Start(Config{Pi: piPath, Args: args, Dir: workDir, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if resp, err := client.Call(ctx, map[string]any{"type": "set_model", "provider": "probe", "modelId": "deepseek-test"}); err != nil || !resp.Success {
		t.Fatalf("set_model: %v %+v", err, resp)
	}
	if resp, err := client.Prompt(ctx, "repeat the same call"); err != nil || !resp.Success {
		t.Fatalf("prompt: %v %+v", err, resp)
	}
	for {
		select {
		case ev := <-client.Events():
			if ev.Type == "agent_settled" {
				return fake.bodies
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for agent_settled")
		}
	}
}

func bodyText(req map[string]any) string {
	b, _ := json.Marshal(req)
	return string(b)
}

// Repeating the exact same codemode call: after 3 in a row the result carries
// the loop-guard note; by 5 in a row the call is blocked with a reason.
func TestLoopGuardNudgesThenBlocksRepeatedCall(t *testing.T) {
	t.Setenv("SWEET_LOOP_GUARD_NUDGE", "3")
	t.Setenv("SWEET_LOOP_GUARD_BLOCK", "5")
	reqs := runLoopGuardScript(t, `const r = await tools.bash({command: "echo loop-probe"}); text(r.output);`, 6)
	if len(reqs) < 5 {
		t.Fatalf("requests = %d, want at least 5", len(reqs))
	}
	// Request n+1 carries the tool result of call n. Nudge appears after the 3rd call.
	if !strings.Contains(bodyText(reqs[3]), "[loop guard]") {
		t.Errorf("request after 3rd repeated call missing loop-guard nudge: %s", bodyText(reqs[3])[:min(len(bodyText(reqs[3])), 1200)])
	}
	// Block appears on the 5th call (seen in the request that follows it).
	if !strings.Contains(bodyText(reqs[5]), "will not produce new information") {
		t.Errorf("request after 5th repeated call missing loop-guard block reason: %s", bodyText(reqs[5])[:min(len(bodyText(reqs[5])), 1200)])
	}
}

// A different call in between resets the run: no nudge or block.
func TestLoopGuardResetsOnDifferentCall(t *testing.T) {
	t.Setenv("SWEET_LOOP_GUARD_NUDGE", "3")
	t.Setenv("SWEET_LOOP_GUARD_BLOCK", "5")
	reqs := runLoopGuardScript(t, `const r = await tools.bash({command: "echo loop-probe"}); text(r.output);`, 2)
	if len(reqs) < 3 {
		t.Fatalf("requests = %d, want at least 3", len(reqs))
	}
	for i, r := range reqs {
		if strings.Contains(bodyText(r), "[loop guard]") {
			t.Errorf("request %d has a loop-guard note although only 2 calls were made: %s", i, bodyText(r)[:min(len(bodyText(r)), 800)])
		}
	}
}
