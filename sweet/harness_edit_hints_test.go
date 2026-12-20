package sweet

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEditHintListsDuplicateLocations(t *testing.T) {
	reqs := runToolLayerScript(t, `
const w = await tools.write({path: "dup.txt", content: "alpha\nbeta\nreturn nil\ngamma\ndelta\nreturn nil\nomega\n"});
const e = await tools.edit({path: "dup.txt", edits: [{oldText: "return nil", newText: "return 1"}]});
text("unexpected");
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{
		"Found 2 occurrences of the text",
		"[edit hint] edits[0] matches 2 places",
		"line 3, line 6",
		"No changes from this edit call were written",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("duplicate edit hint missing %q: %s", want, string(body)[:min(len(body), 2000)])
		}
	}
	if len(reqs) >= 2 {
		t.Logf("second request snippet: %s", body[:min(len(body), 1600)])
	}
}

func TestEditHintIdentifiesFailingEditIndexAndNearestLines(t *testing.T) {
	reqs := runToolLayerScript(t, `
const w = await tools.write({path: "multi.txt", content: "func a() {\n\treturn 1\n}\nfunc b() {\n\treturn 2\n}\n"});
const e = await tools.edit({path: "multi.txt", edits: [{oldText: "func a() {", newText: "func alpha() {"}, {oldText: "\treturn 999", newText: "\treturn 3"}]});
text("unexpected");
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{
		"Could not find edits[1]",
		"[edit hint] edits[1] was not found",
		"Closest actual lines",
		"line 2 (",
		"line 5 (",
		"return 2",
		"No changes from this edit call were written",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing-edit hint missing %q: %s", want, string(body)[:min(len(body), 2000)])
		}
	}
}
