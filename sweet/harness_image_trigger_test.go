package sweet

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// triggerProbeScript loads sweet-image-placeholder.ts directly (no Pi) and
// feeds synthetic message lists to the context handler, so the exact trigger
// timing can be asserted: first request, within-turn tool screenshots, the
// high-water mark, a new user turn, and compaction.
const triggerProbeScript = `
import { readFileSync } from "node:fs";
const ext = (await import(process.argv[2])).default;
const imgs = JSON.parse(readFileSync(process.argv[3], "utf-8"));
const mode = process.argv[4] || "main";

const handlers = {};
const pi = { on(name, fn) { handlers[name] = fn; } };
ext(pi);
const ctx = handlers.context;
if (!ctx) { console.log("FAIL no context handler"); process.exit(1); }

const img = (data) => ({ type: "image", data, mimeType: "image/png" });
const user = (content) => ({ role: "user", content });
const assistant = (content) => ({ role: "assistant", content: content ?? [{ type: "text", text: "ok" }] });
const toolResult = (data) => ({ role: "toolResult", content: [img(data)] });

let session = [];
const call = () => ctx({ messages: structuredClone(session) });
const summarize = (res) => {
  const msgs = res?.messages ?? [];
  let thumbs = 0, pngs = 0;
  for (const m of msgs) {
    if (!Array.isArray(m.content)) continue;
    for (const b of m.content) {
      if (b && b.type === "image") {
        if (b.mimeType === "image/jpeg") thumbs++;
        else pngs++;
      }
    }
  }
  return { defined: res !== undefined, thumbs, pngs };
};
const out = [];
const check = (name, cond, info) => out.push((cond ? "PASS " : "FAIL ") + name + " " + JSON.stringify(info));

if (mode === "main") {
  session = [user([img(imgs.a)])];
  let r = summarize(call());
  check("first-request-no-rewrite", !r.defined, r);

  session.push(assistant(), toolResult(imgs.b));
  r = summarize(call());
  check("within-turn-below-highwater", !r.defined, r);
  session.push(assistant(), toolResult(imgs.c));
  r = summarize(call());
  check("within-turn-at-highwater", !r.defined, r);

  session.push(assistant(), toolResult(imgs.d));
  r = summarize(call());
  check("within-turn-over-highwater-downgrades", r.defined && r.thumbs === 3 && r.pngs === 1, r);

  session.push(user([{ type: "text", text: "next" }]));
  r = summarize(call());
  check("new-user-turn-text-only", r.defined && r.thumbs === 3 && r.pngs === 1, r);

  session.push(user([img(imgs.e)]));
  r = summarize(call());
  check("new-user-turn-with-image", r.defined && r.thumbs === 4 && r.pngs === 1, r);
}

if (mode === "compaction") {
  session = [user([img(imgs.a)]), assistant(), toolResult(imgs.b), assistant(), user([img(imgs.c)])];
  let r = summarize(call());
  check("pre-compaction-baseline", r.defined && r.thumbs === 2 && r.pngs === 1, r);
  session = [user([{ type: "text", text: "summary" }]), user([img(imgs.c)]), assistant(), toolResult(imgs.d)];
  r = summarize(call());
  check("compaction-is-boundary", r.defined && r.thumbs === 1 && r.pngs === 1, r);
  r = summarize(call());
  check("post-compaction-stable", r.defined && r.thumbs === 1 && r.pngs === 1, r);
}

console.log(out.join("\n"));
process.exit(out.some((l) => l.startsWith("FAIL")) ? 1 : 0);
`

func runTriggerProbe(t *testing.T, mode string) []string {
	t.Helper()
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Skip("bun is not on PATH")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "probe.ts")
	if err := os.WriteFile(script, []byte(triggerProbeScript), 0o644); err != nil {
		t.Fatal(err)
	}
	imgs := map[string]string{}
	colors := []struct{ r, g, b uint8 }{{220, 30, 30}, {30, 220, 30}, {30, 30, 220}, {200, 200, 30}, {200, 30, 200}}
	keys := []string{"a", "b", "c", "d", "e"}
	for i, c := range colors {
		imgs[keys[i]] = largePNG(t, 800, 600, c.r, c.g, c.b)
	}
	imgsPath := filepath.Join(dir, "imgs.json")
	raw, _ := json.Marshal(imgs)
	if err := os.WriteFile(imgsPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	extPath, err := filepath.Abs(filepath.Join("harness", "extensions", "sweet-image-placeholder.ts"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bun, script, extPath, imgsPath, mode)
	cmd.Env = append(os.Environ(),
		"SWEET_IMAGE_KEEP=1",
		"SWEET_IMAGE_MAX_FULL=3",
		"SWEET_IMAGE_THUMB_DIR="+filepath.Join(dir, "thumbs"),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("probe %s failed: %v\n%s", mode, err, out)
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		lines = append(lines, strings.TrimSpace(line))
	}
	return lines
}

func assertProbe(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("probe lines = %v, want %v", got, want)
	}
	for i, prefix := range want {
		if !strings.HasPrefix(got[i], prefix) {
			t.Errorf("line %d = %q, want prefix %q", i, got[i], prefix)
		}
	}
}

// TestImageDowngradeTriggerTiming: which requests rewrite old images and
// which leave them alone.
func TestImageDowngradeTriggerTiming(t *testing.T) {
	want := []string{
		"PASS first-request-no-rewrite",
		"PASS within-turn-below-highwater",
		"PASS within-turn-at-highwater",
		"PASS within-turn-over-highwater-downgrades",
		"PASS new-user-turn-text-only",
		"PASS new-user-turn-with-image",
	}
	assertProbe(t, runTriggerProbe(t, "main"), want)
}

// TestImageDowngradeTriggerAfterCompaction: a shrunken message list is a
// boundary and triggers the batch downgrade; the next request is stable.
func TestImageDowngradeTriggerAfterCompaction(t *testing.T) {
	want := []string{
		"PASS pre-compaction-baseline",
		"PASS compaction-is-boundary",
		"PASS post-compaction-stable",
	}
	assertProbe(t, runTriggerProbe(t, "compaction"), want)
}
