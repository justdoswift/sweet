package sweet

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A recursive search is stopped at the short search timeout instead of running
// to the default 300s timeout, and the result tells the model to reconsider the
// search and, failing that, ask the user about a long-running search.
func TestToolLayerSearchTimeoutStopsRecursiveGrep(t *testing.T) {
	t.Setenv("SWEET_SEARCH_TIMEOUT", "1")
	start := time.Now()
	reqs := runToolLayerScript(t, `
let out = "";
try { const r = await tools.bash({command: 'grep -rn needle . ; sleep 5'}); out = "resolved:" + JSON.stringify(r); }
catch (e) { out = "threw:" + String(e); }
text(out);
`)
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Fatalf("search command ran %s, want it stopped at the 1s search timeout", elapsed)
	}
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{"[search timeout", "ask whether", "long-running search"} {
		if !strings.Contains(body, want) {
			t.Errorf("search timeout result missing %q: %s", want, body[:min(len(body), 2000)])
		}
	}
}

// An explicit larger timeout does not bypass the search cap, while ordinary
// non-search commands keep their normal timeout.
func TestToolLayerSearchTimeoutCapsExplicitTimeoutAndLeavesOtherCommands(t *testing.T) {
	t.Setenv("SWEET_SEARCH_TIMEOUT", "1")
	reqs := runToolLayerScript(t, `
const out = [];
try { const r = await tools.bash({command: 'grep -rn needle . ; sleep 5', timeout: 60}); out.push("search-timed-out:" + (r.timed_out === true)); }
catch (e) { out.push("search-err:" + String(e).slice(0, 80)); }
try { const r = await tools.bash({command: 'sleep 2; echo done', timeout: 30}); out.push("plain-exit:" + r.exit_code); }
catch (e) { out.push("plain-err:" + String(e).slice(0, 80)); }
text(JSON.stringify(out));
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{"search-timed-out:true", "plain-exit:0"} {
		if !strings.Contains(body, want) {
			t.Errorf("result missing %q: %s", want, body[:min(len(body), 2000)])
		}
	}
}
