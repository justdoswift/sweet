package sweet

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestDeepSeekExtensionRetriesDegenerateEcho runs a real Pi against a fake
// provider whose first response carries the gateway glitch: the reasoning
// content is duplicated into the reply text and the run stops without doing
// anything. The harness turns that reply into a retryable provider error, so
// Pi retries once with the failed attempt omitted from the retry request.
func TestDeepSeekExtensionRetriesDegenerateEcho(t *testing.T) {
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())

	echo := strings.Repeat("The user wants the pod JDBC way recorded. ", 3)
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		n := len(bodies)
		bodies = append(bodies, body)
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		write := func(delta map[string]any, finish any, usage map[string]any) {
			chunk := map[string]any{
				"id": "chatcmpl-d", "object": "chat.completion.chunk", "created": 1, "model": "deepseek-test",
				"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}},
			}
			if usage != nil {
				chunk["usage"] = usage
			}
			data, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", data)
			if flusher != nil {
				flusher.Flush()
			}
		}
		if n == 0 {
			write(map[string]any{"role": "assistant", "reasoning_content": echo}, nil, nil)
			write(map[string]any{"content": echo}, nil, nil)
			write(map[string]any{}, "stop", map[string]any{"prompt_tokens": 10, "completion_tokens": 40, "total_tokens": 50})
		} else {
			write(map[string]any{"role": "assistant", "reasoning_content": "Retrying properly."}, nil, nil)
			write(map[string]any{"content": "done"}, nil, nil)
			write(map[string]any{}, "stop", map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15})
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(srv.Close)

	agentDir := writeFakeAgentDir(t, srv.URL)
	args := append(HarnessArgs(), "--no-session")
	env := append(os.Environ(), "PI_CODING_AGENT_DIR="+agentDir)
	client, err := Start(Config{Pi: piPath, Args: args, Dir: t.TempDir(), Env: env})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if resp, err := client.Call(ctx, map[string]any{"type": "set_model", "provider": "probe", "modelId": "deepseek-test"}); err != nil || !resp.Success {
		t.Fatalf("set_model: %v %+v", err, resp)
	}
	if resp, err := client.Prompt(ctx, "hello"); err != nil || !resp.Success {
		t.Fatalf("prompt: %v %+v", err, resp)
	}
	settled := false
	sawDone := false
	sawErr := false
	for !settled {
		select {
		case ev := <-client.Events():
			if ev.Type == "message_end" && strings.Contains(string(ev.Message), `"role":"assistant"`) {
				if strings.Contains(string(ev.Message), `"done"`) {
					sawDone = true
				}
				if strings.Contains(string(ev.Message), `"stopReason":"error"`) {
					sawErr = true
				}
			}
			if ev.Type == "agent_settled" {
				settled = true
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for agent_settled")
		}
	}
	mu.Lock()
	reqs := append([]map[string]any(nil), bodies...)
	mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2 (one automatic retry after the degenerate reply)", len(reqs))
	}
	if !sawErr {
		t.Fatal("glitched reply was not turned into a retryable error message")
	}
	if !sawDone {
		t.Fatal("final answer after retry was not received")
	}
	retryBody, _ := json.Marshal(reqs[1])
	if strings.Contains(string(retryBody), "The user wants") {
		t.Fatalf("retry request replayed the glitched echo: %s", string(retryBody))
	}
}
