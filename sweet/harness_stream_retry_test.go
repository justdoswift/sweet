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

// fakeStreamProvider is an OpenAI-compatible endpoint whose SSE stream is
// controlled per request by respond. Request bodies are recorded so tests can
// check what Pi sent on the retry.
type fakeStreamProvider struct {
	mu     sync.Mutex
	bodies []map[string]any
	srv    *httptest.Server
}

func newFakeStreamProvider(t *testing.T, respond func(n int, w http.ResponseWriter, flusher http.Flusher)) *fakeStreamProvider {
	t.Helper()
	f := &fakeStreamProvider{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		n := len(f.bodies)
		f.bodies = append(f.bodies, body)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		respond(n, w, flusher)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeStreamProvider) requests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.bodies...)
}

func writeSSEData(w http.ResponseWriter, flusher http.Flusher, data string) {
	fmt.Fprintf(w, "data: %s\n\n", data)
	if flusher != nil {
		flusher.Flush()
	}
}

func streamChunk(delta map[string]any, finish any) string {
	chunk := map[string]any{
		"id": "chatcmpl-stream", "object": "chat.completion.chunk", "created": 1, "model": "deepseek-test",
		"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}},
	}
	data, _ := json.Marshal(chunk)
	return string(data)
}

func writeGoodStream(w http.ResponseWriter, flusher http.Flusher, text string) {
	writeSSEData(w, flusher, streamChunk(map[string]any{"role": "assistant", "content": text}, nil))
	writeSSEData(w, flusher, streamChunk(map[string]any{}, "stop"))
	writeSSEData(w, flusher, "[DONE]")
}

type streamRetryOutcome struct {
	requests  []map[string]any
	errors    []string
	finalText string
}

// runStreamRetryPrompt sends one prompt to a real Pi loaded with the harness
// against the fake provider, collecting assistant error messages and final
// text. All Pi state lives in temporary directories.
func runStreamRetryPrompt(t *testing.T, f *fakeStreamProvider) streamRetryOutcome {
	t.Helper()
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	agentDir := writeFakeAgentDir(t, f.srv.URL)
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
	out := streamRetryOutcome{}
	settled := false
	for !settled {
		select {
		case ev := <-client.Events():
			if ev.Type == "message_end" && strings.Contains(string(ev.Message), `"role":"assistant"`) {
				var msg struct {
					Content      []map[string]any `json:"content"`
					StopReason   string           `json:"stopReason"`
					ErrorMessage string           `json:"errorMessage"`
				}
				if err := json.Unmarshal(ev.Message, &msg); err == nil {
					if msg.StopReason == "error" {
						out.errors = append(out.errors, msg.ErrorMessage)
					}
					for _, block := range msg.Content {
						if block["type"] == "text" {
							if s, _ := block["text"].(string); s != "" {
								out.finalText += s
							}
						}
					}
				}
			}
			if ev.Type == "agent_settled" {
				settled = true
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for agent_settled")
		}
	}
	out.requests = f.requests()
	return out
}

// TestStreamRetryExtensionRetriesMalformedSSEJSON reproduces the gateway
// truncation seen on 2026-12-23: upstream closes mid-SSE event, OpenAI's SDK
// throws "malformed server-sent event JSON", and Pi must retry automatically
// instead of ending the turn as an unretryable provider error.
func TestStreamRetryExtensionRetriesMalformedSSEJSON(t *testing.T) {
	f := newFakeStreamProvider(t, func(n int, w http.ResponseWriter, flusher http.Flusher) {
		if n == 0 {
			// Cut mid-event: incomplete JSON, no finish_reason and no [DONE].
			fmt.Fprint(w, `data: {"id":"chatcmpl-cut","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"partial`)
			if flusher != nil {
				flusher.Flush()
			}
			return
		}
		writeGoodStream(w, flusher, "done")
	})
	out := runStreamRetryPrompt(t, f)
	if len(out.requests) != 2 {
		t.Fatalf("requests = %d, want 2 (one automatic retry after malformed SSE JSON); errors=%q final=%q", len(out.requests), out.errors, out.finalText)
	}
	errText := strings.Join(out.errors, "\n")
	if !strings.Contains(errText, "malformed server-sent event JSON") {
		t.Fatalf("errors = %q, want the malformed SSE JSON error reported", out.errors)
	}
	if !strings.Contains(errText, "Provider returned an error") {
		t.Fatalf("errors = %q, want the truncated stream rewritten as a retryable provider error", out.errors)
	}
	if !strings.Contains(out.finalText, "done") {
		t.Fatalf("final text = %q, want the retried reply", out.finalText)
	}
	retryBody, _ := json.Marshal(out.requests[1])
	if strings.Contains(string(retryBody), "malformed server-sent event JSON") {
		t.Fatalf("retry request replayed the failed error message: %s", retryBody)
	}
}

// TestStreamRetryExtensionRetriesUnavailableModel covers a gateway that
// answers 200 and reports in the body that the routed model is momentarily
// unloaded ("This model is unavailable right now. Please retry in a moment or
// switch models."). Pi's classifier does not recognize that wording, so without
// the rewrite the turn ends and the user has to resend by hand.
func TestStreamRetryExtensionRetriesUnavailableModel(t *testing.T) {
	f := newFakeStreamProvider(t, func(n int, w http.ResponseWriter, flusher http.Flusher) {
		if n == 0 {
			writeSSEData(w, flusher, `{"error":{"message":"This model is unavailable right now. Please retry in a moment or switch models.","type":"unavailable_model"}}`)
			return
		}
		writeGoodStream(w, flusher, "done")
	})
	out := runStreamRetryPrompt(t, f)
	if len(out.requests) != 2 {
		t.Fatalf("requests = %d, want 2 (one automatic retry after an unavailable model); errors=%q final=%q", len(out.requests), out.errors, out.finalText)
	}
	errText := strings.Join(out.errors, "\n")
	if !strings.Contains(strings.ToLower(errText), "unavailable") {
		t.Fatalf("errors = %q, want the unavailable model error reported", out.errors)
	}
	if !strings.Contains(out.finalText, "done") {
		t.Fatalf("final text = %q, want the retried reply", out.finalText)
	}
}

// TestStreamRetryExtensionRetriesMissingFinishReason covers a stream that
// closes without any choice finish_reason: the reply has no stop, and Pi must
// classify it as retryable rather than accepting the truncated response.
func TestStreamRetryExtensionRetriesMissingFinishReason(t *testing.T) {
	f := newFakeStreamProvider(t, func(n int, w http.ResponseWriter, flusher http.Flusher) {
		if n == 0 {
			writeSSEData(w, flusher, streamChunk(map[string]any{"role": "assistant", "content": "partial"}, nil))
			writeSSEData(w, flusher, "[DONE]")
			return
		}
		writeGoodStream(w, flusher, "done")
	})
	out := runStreamRetryPrompt(t, f)
	if len(out.requests) != 2 {
		t.Fatalf("requests = %d, want 2 (one automatic retry after a stream without finish_reason); errors=%q final=%q", len(out.requests), out.errors, out.finalText)
	}
	errText := strings.Join(out.errors, "\n")
	if !strings.Contains(errText, "finish_reason") {
		t.Fatalf("errors = %q, want the missing finish_reason reported", out.errors)
	}
	if !strings.Contains(out.finalText, "done") {
		t.Fatalf("final text = %q, want the retried reply", out.finalText)
	}
}
