package sweet

import (
	"encoding/json"
	"strings"
	"testing"
)

// tools.search finds matches quickly (ripgrep-backed when available) and
// respects the default exclusions.
func TestToolLayerSearchToolFindsMatches(t *testing.T) {
	reqs := runToolLayerScript(t, `
await tools.write({path: "src/a.txt", content: "hello needle world\n"});
await tools.write({path: "src/b.txt", content: "nothing here\n"});
const r = await tools.search({pattern: "needle"});
text("SEARCHRESULT:" + JSON.stringify(r));
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	raw, _ := json.Marshal(reqs[1])
	var body struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	var result string
	for _, m := range body.Messages {
		if m.Role != "tool" {
			continue
		}
		var s string
		if json.Unmarshal(m.Content, &s) == nil && strings.Contains(s, "SEARCHRESULT:") {
			result = s
		}
	}
	if result == "" {
		t.Fatalf("no SEARCHRESULT tool message in request: %s", string(raw)[:min(len(raw), 1500)])
	}
	i := strings.Index(result, "SEARCHRESULT:")
	got := result[i:]
	for _, want := range []string{"a.txt", "needle"} {
		if !strings.Contains(got, want) {
			t.Errorf("search result missing %q: %s", want, got[:min(len(got), 800)])
		}
	}
	if strings.Contains(got, "b.txt") {
		t.Errorf("search result included a non-matching file: %s", got[:min(len(got), 800)])
	}
}
