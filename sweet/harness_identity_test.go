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

func TestIdentityExtensionSendsSweetUserAgent(t *testing.T) {
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_VERSION", Version)

	var mu sync.Mutex
	var userAgents []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		userAgents = append(userAgents, r.Header.Get("User-Agent"))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		write := func(delta map[string]any, finish any, usage map[string]any) {
			chunk := map[string]any{
				"id": "chatcmpl-ua", "object": "chat.completion.chunk", "created": 1, "model": "deepseek-test",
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
		write(map[string]any{"role": "assistant", "content": "ok"}, nil, nil)
		write(map[string]any{}, "stop", map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2})
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	agentDir := writeFakeAgentDir(t, srv.URL)
	args := append(HarnessArgs(), "--no-session")
	client, err := Start(Config{Pi: piPath, Args: args, Dir: t.TempDir(), Env: append(os.Environ(), "PI_CODING_AGENT_DIR="+agentDir)})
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
	for {
		select {
		case ev := <-client.Events():
			if ev.Type == "agent_settled" {
				goto done
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for agent_settled")
		}
	}
done:
	mu.Lock()
	got := append([]string(nil), userAgents...)
	mu.Unlock()
	if len(got) == 0 {
		t.Fatal("no provider request was recorded")
	}
	for _, ua := range got {
		if !strings.HasPrefix(ua, "Sweet/"+Version+" ") || !strings.Contains(ua, "(") {
			t.Errorf("User-Agent = %q, want Sweet/%s (...)", ua, Version)
		}
		if strings.HasPrefix(ua, "pi/") {
			t.Errorf("User-Agent = %q, still identifies as pi", ua)
		}
	}
}
