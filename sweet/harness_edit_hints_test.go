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

func TestEditHintShowsIndentMismatch(t *testing.T) {
	reqs := runToolLayerScript(t, `
await tools.write({path:"indent.txt", content:"func f() {\n    return 1\n}\n"});
let msg = "";
try { await tools.edit({path:"indent.txt", edits:[{oldText:"\treturn 1", newText:"\treturn 2"}]}); } catch (e) { msg = String(e); }
text(msg);
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{
		"[edit hint] edits[0] was not found",
		"100% text match; whitespace/case differs",
		"Likely mismatch:",
		"oldText line 1 vs file line 2",
		"leading whitespace differs",
		"oldText: 1 tab; file: 4 spaces",
		"tools.read({path:",
		"offset: 1, limit: 5",
		"No changes from this edit call were written",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("indent hint missing %q: %s", want, body[:min(len(body), 2500)])
		}
	}
}

func TestEditHintShowsLaterLineMismatch(t *testing.T) {
	reqs := runToolLayerScript(t, `
await tools.write({path:"multi-mismatch.txt", content:"func f() {\n\tfirst\n\tsecond\n}\n"});
let msg = "";
try { await tools.edit({path:"multi-mismatch.txt", edits:[{oldText:"func f() {\n\tfirst\n\twrong", newText:"func g() {"}]}); } catch (e) { msg = String(e); }
text(msg);
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{
		"[edit hint] edits[0] was not found",
		"Likely mismatch:",
		"oldText line 3 vs file line 3: first difference at column 2",
		"tools.read({path:",
		"offset: 1, limit: 7",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("multi-line hint missing %q: %s", want, body[:min(len(body), 3000)])
		}
	}
}

func TestEditHintExplainsOverlappingEdits(t *testing.T) {
	reqs := runToolLayerScript(t, `
await tools.write({path:"overlap.txt", content:"alpha\nbeta\ngamma\n"});
let msg = "";
try { await tools.edit({path:"overlap.txt", edits:[{oldText:"alpha\nbeta", newText:"x"},{oldText:"beta\ngamma", newText:"y"}]}); } catch (e) { msg = String(e); }
text(msg);
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{
		"[edit hint] edits[0] and edits[1] overlap",
		"Merge them into one edit",
		"No changes from this edit call were written",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("overlap hint missing %q: %s", want, body[:min(len(body), 2500)])
		}
	}
}
