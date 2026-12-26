package sweet

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestToolLayerBashTimeoutIsSoft(t *testing.T) {
	reqs := runToolLayerScript(t, `
const r = await tools.bash({command: "echo before-timeout; sleep 3; echo after-timeout", timeout: 1});
text(JSON.stringify({timed_out: r.timed_out, exit_code: r.exit_code, output: r.output, next: "continued-after-timeout"}));
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{"timed_out", "exit_code", "-1", "continued-after-timeout", "before-timeout"} {
		if want == "-1" && !strings.Contains(body, "-1") {
			t.Errorf("soft timeout result missing exit code -1: %s", body[max(0, len(body)-1200):])
			continue
		}
		if !strings.Contains(body, want) {
			t.Errorf("soft timeout result missing %q: %s", want, body[:min(len(body), 2500)])
		}
	}
}

func TestToolLayerResourceHintOnExit137(t *testing.T) {
	reqs := runToolLayerScript(t, `
let out = "";
try { const r = await tools.bash({command: "exit 137", timeout: 5}); out = "resolved:" + JSON.stringify(r); }
catch (e) { out = "threw:" + String(e); }
text(out);
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{"[resource hint]", "exit_code", "137", "lower build/test parallelism"} {
		if !strings.Contains(body, want) {
			t.Errorf("resource failure result missing %q: %s", want, body[:min(len(body), 2500)])
		}
	}
}

func TestToolLayerEditMismatchShowsNearestLine(t *testing.T) {
	reqs := runToolLayerScript(t, `
await tools.write({path: "hint-test.txt", content: "// header\nconst answer = 42;\n// footer\n"});
let msg = "";
try {
  await tools.edit({path: "hint-test.txt", edits: [{oldText: "const answer = 43;", newText: "const answer = 44;"}]});
} catch (e) { msg = String(e); }
text(msg);
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{"[edit hint] edits[0] was not found", "line 2 (", "const answer = 42;", "No changes from this edit call were written"} {
		if !strings.Contains(body, want) {
			t.Errorf("edit mismatch hint missing %q: %s", want, body[:min(len(body), 2500)])
		}
	}
}

func TestChecklistValidationListsStatusesAndExample(t *testing.T) {
	reqs := runToolLayerScript(t, `
let msg = "";
try {
  await tools.checklist({todos: [{text: "Read the code", status: "in_progress"}, {text: "Run tests"}]});
} catch (e) { msg = String(e); }
text(msg);
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{"todos[1].status is required", "pending | in_progress | completed", "Example:"} {
		if !strings.Contains(body, want) {
			t.Errorf("checklist validation message missing %q: %s", want, body[:min(len(body), 2500)])
		}
	}
}
