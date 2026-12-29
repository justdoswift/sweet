package sweet

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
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
// text reply, or with a tool call when a script is configured.
type fakeImageProvider struct {
	mu     sync.Mutex
	bodies []map[string]any
	srv    *httptest.Server
	tool   map[string]any // when set, the first request asks for this tool call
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
		n := len(f.bodies)
		tool := f.tool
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
		if n == 1 && tool != nil {
			args, _ := json.Marshal(tool["args"])
			write(map[string]any{
				"role": "assistant",
				"tool_calls": []map[string]any{{
					"index": 0, "id": "call_probe_1", "type": "function",
					"function": map[string]any{"name": tool["name"], "arguments": string(args)},
				}},
			}, nil)
			write(map[string]any{}, "tool_calls")
		} else {
			write(map[string]any{"role": "assistant", "content": "ok"}, nil)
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

// imageParts returns the data URLs of every image part in a request.
func imageParts(req map[string]any) []string {
	var out []string
	msgs, _ := req["messages"].([]any)
	for _, m := range msgs {
		msg, _ := m.(map[string]any)
		content, ok := msg["content"].([]any)
		if !ok {
			continue
		}
		for _, c := range content {
			part, _ := c.(map[string]any)
			switch part["type"] {
			case "image_url":
				switch u := part["image_url"].(type) {
				case map[string]any:
					if s, ok := u["url"].(string); ok {
						out = append(out, s)
					}
				case string:
					out = append(out, u)
				}
			case "image":
				if s, ok := part["data"].(string); ok {
					mime, _ := part["mimeType"].(string)
					out = append(out, "data:"+mime+";base64,"+s)
				}
			}
		}
	}
	return out
}

func countImageParts(req map[string]any) int { return len(imageParts(req)) }

// requestText serializes a request without escaping < and >.
func requestText(req map[string]any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(req)
	return buf.String()
}

// largePNG returns a deterministic PNG bigger than the default thumbnail side.
func largePNG(t *testing.T, w, h int, r, g, b uint8) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(int(r) + x%40), G: uint8(int(g) + y%40), B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func startImageClient(t *testing.T, fake *fakeImageProvider, args []string, workDir string) (*Client, context.Context, context.CancelFunc, string) {
	t.Helper()
	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH")
	}
	agentDir := writeImageAgentDir(t, fake.srv.URL)
	env := append(os.Environ(), "PI_CODING_AGENT_DIR="+agentDir)
	client, err := Start(Config{Pi: piPath, Args: args, Dir: workDir, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	if resp, err := client.Call(ctx, map[string]any{"type": "set_model", "provider": "probe", "modelId": "deepseek-test"}); err != nil || !resp.Success {
		t.Fatalf("set_model: %v %+v", err, resp)
	}
	return client, ctx, cancel, agentDir
}

func promptImageSettle(t *testing.T, client *Client, ctx context.Context, text string, images ...string) {
	t.Helper()
	var imgs []Image
	for _, data := range images {
		imgs = append(imgs, Image{Type: "image", Data: data, MimeType: "image/png"})
	}
	resp, err := client.Prompt(ctx, text, imgs...)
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

// TestImageThumbnailsReplaceOldImagesAtTurnBoundary: with SWEET_IMAGE_KEEP=1,
// after three image prompts the newest request keeps the latest image intact
// and carries the two older ones as small JPEG thumbnails (not text
// placeholders), while the session file still holds every original.
func TestImageThumbnailsReplaceOldImagesAtTurnBoundary(t *testing.T) {
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_IMAGE_KEEP", "1")
	t.Setenv("SWEET_IMAGE_THUMB_DIR", t.TempDir())
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))

	fake := newFakeImageProvider(t)
	client, ctx, _, agentDir := startImageClient(t, fake, HarnessArgs(), t.TempDir())
	imgs := []string{
		largePNG(t, 800, 600, 220, 30, 30),
		largePNG(t, 800, 600, 30, 220, 30),
		largePNG(t, 800, 600, 30, 30, 220),
	}
	promptImageSettle(t, client, ctx, "first", imgs[0])
	promptImageSettle(t, client, ctx, "second", imgs[1])
	promptImageSettle(t, client, ctx, "third", imgs[2])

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
	last := reqs[len(reqs)-1]
	parts := imageParts(last)
	if len(parts) != 3 {
		t.Fatalf("last request image parts = %d, want 3 (2 thumbnails + newest intact)", len(parts))
	}
	lastText := requestText(last)
	if strings.Contains(lastText, "<image data URL omitted:") {
		t.Errorf("last request still used the text placeholder instead of thumbnails")
	}
	if !strings.Contains(lastText, imgs[2]) {
		t.Errorf("last request lost the newest image payload")
	}
	if strings.Contains(lastText, imgs[0]) || strings.Contains(lastText, imgs[1]) {
		t.Errorf("last request still carries an older full-size image payload")
	}
	thumbs := 0
	for _, p := range parts {
		if !strings.HasPrefix(p, "data:image/jpeg;base64,") {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(p, "data:image/jpeg;base64,"))
		if err != nil {
			t.Fatalf("thumbnail is not base64: %v", err)
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("thumbnail is not a JPEG: %v", err)
		}
		if cfg.Width > 512 || cfg.Height > 512 {
			t.Errorf("thumbnail %dx%d exceeds the 512px side", cfg.Width, cfg.Height)
		}
		if cfg.Width != 512 || cfg.Height != 384 {
			t.Errorf("thumbnail %dx%d, want 512x384 (800x600 scaled)", cfg.Width, cfg.Height)
		}
		thumbs++
	}
	if thumbs != 2 {
		t.Errorf("expected 2 JPEG thumbnails, got %d", thumbs)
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

// TestImageThumbnailsDisabled: with SWEET_IMAGE_PLACEHOLDER=off the request
// keeps every image untouched.
func TestImageThumbnailsDisabled(t *testing.T) {
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_IMAGE_KEEP", "1")
	t.Setenv("SWEET_IMAGE_PLACEHOLDER", "off")
	t.Setenv("SWEET_IMAGE_THUMB_DIR", t.TempDir())
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))

	fake := newFakeImageProvider(t)
	client, ctx, _, _ := startImageClient(t, fake, append(HarnessArgs(), "--no-session"), t.TempDir())
	img1 := largePNG(t, 800, 600, 200, 60, 60)
	img2 := largePNG(t, 800, 600, 60, 200, 60)
	promptImageSettle(t, client, ctx, "first", img1)
	promptImageSettle(t, client, ctx, "second", img2)

	reqs := fake.requests()
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	last := reqs[len(reqs)-1]
	if got := countImageParts(last); got != 2 {
		t.Errorf("last request image parts = %d, want 2 when disabled", got)
	}
	text := requestText(last)
	if strings.Contains(text, "data:image/jpeg;base64,") || strings.Contains(text, "<image data URL omitted:") {
		t.Errorf("images were rewritten while SWEET_IMAGE_PLACEHOLDER=off")
	}
	if !strings.Contains(text, img1) || !strings.Contains(text, img2) {
		t.Errorf("original image payloads missing while disabled")
	}
}

// TestImagesAreNotRewrittenWithinTurn: images that arrive during a turn (tool
// results) must not rewrite earlier images; the downgrade waits for the next
// user turn boundary.
func TestImagesAreNotRewrittenWithinTurn(t *testing.T) {
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_IMAGE_KEEP", "1")
	t.Setenv("SWEET_IMAGE_THUMB_DIR", t.TempDir())
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))

	workDir := t.TempDir()
	toolImg := largePNG(t, 800, 600, 40, 120, 220)
	raw, _ := base64.StdEncoding.DecodeString(toolImg)
	imgPath := filepath.Join(workDir, "shot.png")
	if err := os.WriteFile(imgPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	fake := newFakeImageProvider(t)
	fake.tool = map[string]any{"name": "read", "args": map[string]any{"path": imgPath}}
	client, ctx, _, _ := startImageClient(t, fake, HarnessArgs(), workDir)
	userImg := largePNG(t, 800, 600, 220, 60, 60)
	promptImageSettle(t, client, ctx, "look", userImg)

	reqs := fake.requests()
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want 2 (prompt + tool result round)", len(reqs))
	}
	second := requestText(reqs[1])
	if !strings.Contains(second, userImg) {
		t.Errorf("within-turn request rewrote the user image before the turn boundary")
	}
	if strings.Contains(second, "data:image/jpeg;base64,") {
		t.Errorf("within-turn request already carried a thumbnail")
	}
	if got := countImageParts(reqs[1]); got != 2 {
		t.Errorf("second request image parts = %d, want 2 (user + tool result)", got)
	}
}

// TestSmallImagesAreKeptIntact: an image already within the thumbnail size is
// left exactly as it was (sips would otherwise upscale it to the max side).
func TestSmallImagesAreKeptIntact(t *testing.T) {
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_IMAGE_KEEP", "1")
	t.Setenv("SWEET_IMAGE_THUMB_DIR", t.TempDir())
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))

	fake := newFakeImageProvider(t)
	client, ctx, _, _ := startImageClient(t, fake, HarnessArgs(), t.TempDir())
	imgs := []string{
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC",
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGNg+M8AAAICAQB7CYF4AAAAAElFTkSuQmCC",
	}
	promptImageSettle(t, client, ctx, "first", imgs[0])
	promptImageSettle(t, client, ctx, "second", imgs[1])

	reqs := fake.requests()
	last := requestText(reqs[len(reqs)-1])
	if !strings.Contains(last, imgs[0]) || !strings.Contains(last, imgs[1]) {
		t.Errorf("small images were rewritten instead of kept intact")
	}
	if strings.Contains(last, "data:image/jpeg;base64,") {
		t.Errorf("small images were converted to JPEG")
	}
}

// TestImageMaxFullHighWaterMark: inside one turn, once the number of
// full-resolution images exceeds SWEET_IMAGE_MAX_FULL the older ones are
// downgraded in one batch (the newest KEEP stay intact).
func TestImageMaxFullHighWaterMark(t *testing.T) {
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_IMAGE_KEEP", "1")
	t.Setenv("SWEET_IMAGE_MAX_FULL", "1")
	t.Setenv("SWEET_IMAGE_THUMB_DIR", t.TempDir())
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))

	workDir := t.TempDir()
	toolImg := largePNG(t, 800, 600, 40, 120, 220)
	raw, _ := base64.StdEncoding.DecodeString(toolImg)
	imgPath := filepath.Join(workDir, "shot.png")
	if err := os.WriteFile(imgPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	fake := newFakeImageProvider(t)
	fake.tool = map[string]any{"name": "read", "args": map[string]any{"path": imgPath}}
	client, ctx, _, _ := startImageClient(t, fake, HarnessArgs(), workDir)
	userImg := largePNG(t, 800, 600, 220, 60, 60)
	promptImageSettle(t, client, ctx, "look", userImg)

	reqs := fake.requests()
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	second := requestText(reqs[1])
	if strings.Contains(second, userImg) {
		t.Errorf("user image stayed full-size past SWEET_IMAGE_MAX_FULL")
	}
	if !strings.Contains(second, "data:image/jpeg;base64,") {
		t.Errorf("older image was not downgraded to a JPEG thumbnail")
	}
	if got := countImageParts(reqs[1]); got != 2 {
		t.Errorf("second request image parts = %d, want 2 (thumbnail + newest full)", got)
	}
}

// avgColor decodes an image data URL and returns its average RGB.
func avgColor(t *testing.T, dataURL string) (int, int, int, int, int) {
	t.Helper()
	i := strings.Index(dataURL, ",")
	if i < 0 {
		t.Fatalf("not a data URL: %.60s", dataURL)
	}
	raw, err := base64.StdEncoding.DecodeString(dataURL[i+1:])
	if err != nil {
		t.Fatalf("bad base64: %v", err)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("bad image: %v", err)
	}
	b := img.Bounds()
	var sr, sg, sb, n int64
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			sr += int64(r >> 8)
			sg += int64(g >> 8)
			sb += int64(bl >> 8)
			n++
		}
	}
	return int(sr / n), int(sg / n), int(sb / n), b.Dx(), b.Dy()
}

// TestMultiTurnImageDowngradeIsStable runs a multi-turn conversation with
// images and a mid-turn tool screenshot. It checks that: thumbnails keep the
// original content (dominant colour preserved, 512px side), the same image
// always produces byte-identical thumbnail bytes on every later request, and
// messages keep their exact bytes inside a turn and across a boundary that has
// nothing new to downgrade.
func TestMultiTurnImageDowngradeIsStable(t *testing.T) {
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	t.Setenv("SWEET_IMAGE_KEEP", "2")
	t.Setenv("SWEET_IMAGE_THUMB_DIR", t.TempDir())
	t.Setenv("SWEET_OUTPUT_DIR", filepath.Join(t.TempDir(), "output"))

	workDir := t.TempDir()
	toolImg := largePNG(t, 800, 600, 40, 120, 220) // blue-ish tool screenshot
	raw, _ := base64.StdEncoding.DecodeString(toolImg)
	imgPath := filepath.Join(workDir, "shot.png")
	if err := os.WriteFile(imgPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	fake := newFakeImageProvider(t)
	fake.tool = map[string]any{"name": "read", "args": map[string]any{"path": imgPath}}
	client, ctx, _, _ := startImageClient(t, fake, HarnessArgs(), workDir)

	red := largePNG(t, 800, 600, 220, 30, 30)
	green := largePNG(t, 800, 600, 30, 220, 30)
	purple := largePNG(t, 800, 600, 220, 30, 220)

	promptImageSettle(t, client, ctx, "turn 1", red) // req1 + req2 (tool result)
	promptImageSettle(t, client, ctx, "turn 2", green)
	promptImageSettle(t, client, ctx, "turn 3") // text only: boundary, nothing new to downgrade
	promptImageSettle(t, client, ctx, "turn 4", purple)

	reqs := fake.requests()
	if len(reqs) < 5 {
		t.Fatalf("requests = %d, want at least 5", len(reqs))
	}
	p1 := imageParts(reqs[0])
	p2 := imageParts(reqs[1])
	p3 := imageParts(reqs[2])
	p4 := imageParts(reqs[3])
	p5 := imageParts(reqs[4])

	// Turn 1: the user image stays intact inside the turn.
	if len(p1) != 1 || !strings.Contains(p1[0], red) {
		t.Fatalf("req1 parts = %d, want the red image intact", len(p1))
	}
	if len(p2) != 2 || p2[0] != p1[0] {
		t.Fatalf("within-turn request rewrote the user image (parts=%d)", len(p2))
	}
	if !strings.HasPrefix(p2[1], "data:image/") {
		t.Fatalf("tool screenshot missing from within-turn request")
	}

	// Turn 2 (new user message): keep newest 2 (tool shot + green), downgrade red.
	if len(p3) != 3 {
		t.Fatalf("req3 parts = %d, want 3", len(p3))
	}
	if !strings.HasPrefix(p3[0], "data:image/jpeg;base64,") {
		t.Fatalf("req3 oldest image was not downgraded to JPEG")
	}
	if p3[1] != p2[1] || p3[2] != p2[0] && !strings.Contains(p3[2], green) {
		// p3[1] must be the untouched tool screenshot, p3[2] the new green image
		t.Fatalf("req3 kept images changed unexpectedly")
	}

	// Turn 3 (text only, same images): byte-identical image parts to turn 2.
	if len(p4) != len(p3) {
		t.Fatalf("req4 parts = %d, want %d", len(p4), len(p3))
	}
	for i := range p3 {
		if p4[i] != p3[i] {
			t.Errorf("image part %d changed across a boundary with nothing new to downgrade", i)
		}
	}

	// Turn 4: purple arrives; red thumbnail must be byte-identical to before,
	// the tool screenshot becomes a thumbnail, green and purple stay intact.
	if len(p5) != 4 {
		t.Fatalf("req5 parts = %d, want 4", len(p5))
	}
	if p5[0] != p3[0] {
		t.Errorf("red thumbnail bytes changed between turns (cache prefix would break)")
	}
	if !strings.HasPrefix(p5[1], "data:image/jpeg;base64,") {
		t.Errorf("tool screenshot was not downgraded on the next boundary")
	}
	if !strings.Contains(p5[2], green) {
		t.Errorf("green image lost its full payload")
	}
	if !strings.Contains(p5[3], purple) {
		t.Errorf("purple image lost its full payload")
	}

	// Content check: the red thumbnail still reads as red, the tool thumbnail
	// as blue-ish, both at 512px on the long side.
	r, g, b, w, h := avgColor(t, p5[0])
	if w != 512 || h != 384 {
		t.Errorf("red thumbnail %dx%d, want 512x384", w, h)
	}
	if r < 150 || g > 90 || b > 90 {
		t.Errorf("red thumbnail lost its content: avg rgb=(%d,%d,%d)", r, g, b)
	}
	r, g, b, w, h = avgColor(t, p5[1])
	if w != 512 || h != 384 {
		t.Errorf("tool thumbnail %dx%d, want 512x384", w, h)
	}
	if b < 150 || r > 110 {
		t.Errorf("tool thumbnail lost its content: avg rgb=(%d,%d,%d)", r, g, b)
	}
}
