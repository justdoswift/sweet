package sweet

import (
	"bytes"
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

// fakeImageProvider records every request body and answers each with a short
// text reply. Used to inspect how the request payload represents images.
type fakeImageProvider struct {
	mu     sync.Mutex
	bodies []map[string]any
	srv    *httptest.Server
}

func newFakeImageProvider(t *testing.T) *fakeImageProvider {
	t.Helper()
	f := &fakeImageProvider{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		write := func(delta map[string]any, finish any) {
			chunk := map[string]any{
				"id": "chatcmpl-image", "object": "chat.completion.chunk", "created": 1, "model": "deepseek-test",
				"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}},
			}
			data, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", data)
			if flusher != nil {
				flusher.Flush()
			}
		}
		write(map[string]any{"role": "assistant", "content": "ok"}, nil)
		write(map[string]any{}, "stop")
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeImageProvider) requests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.bodies...)
}

func writeImageAgentDir(t *testing.T, baseURL string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	models := map[string]any{
		"providers": map[string]any{
			"probe": map[string]any{
				"api": "openai-completions", "apiKey": "test", "baseUrl": baseURL + "/v1",
				"models": []map[string]any{{
					"id": "deepseek-test", "name": "DeepSeek Test", "reasoning": false,
					"contextWindow": 100000, "maxTokens": 4096, "input": []string{"text", "image"},
					"cost": map[string]any{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0},
				}},
			},
		},
	}
	data, _ := json.Marshal(models)
	if err := os.WriteFile(filepath.Join(dir, "models.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// countImageParts counts how many image parts the provider saw in a request.
func countImageParts(req map[string]any) int {
	n := 0
	msgs, _ := req["messages"].([]any)
	for _, m := range msgs {
		msg, _ := m.(map[string]any)
		content, ok := msg["content"].([]any)
		if !ok {
			continue
		}
		for _, c := range content {
			part, _ := c.(map[string]any)
			if part["type"] == "image_url" || part["type"] == "image" || part["type"] == "input_image" {
				n++
			}
		}
	}
	return n
}

// requestText serializes a request without escaping < and >, so placeholder
// text like "<image data URL omitted: N bytes>" can be matched literally.
func requestText(req map[string]any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(req)
	return buf.String()
}

// TestImagePlaceholderKeepsRecentImages: with SWEET_IMAGE_KEEP=1, after three
// image prompts the newest request must carry only the latest image as an
// image part, the two older ones as text placeholders, while the first request
// still carried its image intact.
func TestImagePlaceholderKeepsRecentImages(t *testing.T) {
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_IMAGE_KEEP", "1")
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))

	fake := newFakeImageProvider(t)
	agentDir := writeImageAgentDir(t, fake.srv.URL)
	env := append(os.Environ(), "PI_CODING_AGENT_DIR="+agentDir)
	args := HarnessArgs()
	client, err := Start(Config{Pi: piPath, Args: args, Dir: t.TempDir(), Env: env})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if resp, err := client.Call(ctx, map[string]any{"type": "set_model", "provider": "probe", "modelId": "deepseek-test"}); err != nil || !resp.Success {
		t.Fatalf("set_model: %v %+v", err, resp)
	}
	// Three distinct 1x1 PNGs (red, green, blue) so each payload is identifiable.
	imgs := []string{
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC",
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGNg+M8AAAICAQB7CYF4AAAAAElFTkSuQmCC",
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGNgYPgPAAEDAQAIicLsAAAAAElFTkSuQmCC",
	}
	settle := func(text string, img string) {
		t.Helper()
		resp, err := client.Prompt(ctx, text, Image{Type: "image", Data: img, MimeType: "image/png"})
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
	settle("first", imgs[0])
	settle("second", imgs[1])
	settle("third", imgs[2])

	reqs := fake.requests()
	if len(reqs) < 3 {
		t.Fatalf("requests = %d, want at least 3", len(reqs))
	}
	if got := countImageParts(reqs[0]); got != 1 {
		t.Errorf("first request image parts = %d, want 1", got)
	}
	if !strings.Contains(requestText(reqs[0]), imgs[0]) {
		t.Errorf("first request does not carry the first image payload intact")
	}
	last := requestText(reqs[len(reqs)-1])
	if got := countImageParts(reqs[len(reqs)-1]); got != 1 {
		t.Errorf("last request image parts = %d, want 1 (only the newest image kept)", got)
	}
	if !strings.Contains(last, "<image data URL omitted:") {
		t.Errorf("last request has no image placeholder text")
	}
	if strings.Contains(last, imgs[0]) || strings.Contains(last, imgs[1]) {
		t.Errorf("last request still carries an older image payload")
	}
	if !strings.Contains(last, imgs[2]) {
		t.Errorf("last request lost the newest image payload")
	}
	// The rewrite is request-only: the session file on disk must still hold
	// every original image payload.
	sessionData := readSessionFiles(t, agentDir)
	for i, img := range imgs {
		if !strings.Contains(sessionData, img) {
			t.Errorf("session file lost original image %d", i)
		}
	}
}

func readSessionFiles(t *testing.T, agentDir string) string {
	t.Helper()
	var sb strings.Builder
	_ = filepath.Walk(filepath.Join(agentDir, "sessions"), func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		if data, err := os.ReadFile(path); err == nil {
			sb.Write(data)
		}
		return nil
	})
	return sb.String()
}

// TestImagePlaceholderDisabled: with SWEET_IMAGE_PLACEHOLDER=off the request
// keeps every image, as before the extension existed.
func TestImagePlaceholderDisabled(t *testing.T) {
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_IMAGE_KEEP", "1")
	t.Setenv("SWEET_IMAGE_PLACEHOLDER", "off")
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))

	fake := newFakeImageProvider(t)
	agentDir := writeImageAgentDir(t, fake.srv.URL)
	env := append(os.Environ(), "PI_CODING_AGENT_DIR="+agentDir)
	client, err := Start(Config{Pi: piPath, Args: append(HarnessArgs(), "--no-session"), Dir: t.TempDir(), Env: env})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if resp, err := client.Call(ctx, map[string]any{"type": "set_model", "provider": "probe", "modelId": "deepseek-test"}); err != nil || !resp.Success {
		t.Fatalf("set_model: %v %+v", err, resp)
	}
	img := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC"
	for _, text := range []string{"first", "second"} {
		resp, err := client.Prompt(ctx, text, Image{Type: "image", Data: img, MimeType: "image/png"})
		if err != nil || !resp.Success {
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
	}
	reqs := fake.requests()
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	last := requestText(reqs[len(reqs)-1])
	if strings.Contains(last, "<image data URL omitted:") {
		t.Errorf("placeholder written while SWEET_IMAGE_PLACEHOLDER=off")
	}
	if got := countImageParts(reqs[len(reqs)-1]); got != 2 {
		t.Errorf("last request image parts = %d, want 2 when disabled", got)
	}
}
