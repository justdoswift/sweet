package sweet

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A download/install command without an explicit timeout is stopped at the
// short network timeout, and the result asks the model to estimate the speed
// and project the total time before waiting longer.
func TestToolLayerNetworkTimeoutFirstLook(t *testing.T) {
	t.Setenv("SWEET_NETWORK_TIMEOUT", "1")
	start := time.Now()
	reqs := runToolLayerScript(t, `
let out = "";
try { const r = await tools.bash({command: 'curl -sS -m 3 http://127.0.0.1:1/ >/dev/null 2>&1; sleep 5'}); out = "resolved:" + JSON.stringify(r); }
catch (e) { out = "threw:" + String(e); }
text(out);
`)
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Fatalf("network command ran %s, want it stopped at the 1s network timeout", elapsed)
	}
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{"[network timeout", "10 minutes", "warn the user"} {
		if !strings.Contains(body, want) {
			t.Errorf("network timeout result missing %q: %s", want, body[:min(len(body), 2000)])
		}
	}
}

// An explicit timeout is respected for network commands (up to the ceiling),
// and a git history search gets the short search timeout.
func TestToolLayerNetworkExplicitTimeoutAndGitHistorySearch(t *testing.T) {
	t.Setenv("SWEET_NETWORK_TIMEOUT", "1")
	t.Setenv("SWEET_SEARCH_TIMEOUT", "1")
	reqs := runToolLayerScript(t, `
const out = [];
try { const r = await tools.bash({command: 'curl -sS -m 2 http://127.0.0.1:1/ >/dev/null 2>&1; sleep 2; echo done', timeout: 10}); out.push("network-explicit-exit:" + r.exit_code); }
catch (e) { out.push("network-err:" + String(e).slice(0, 80)); }
try { const r = await tools.bash({command: 'git log -S needle --all ; sleep 5'}); out.push("git-search-timed-out:" + (r.timed_out === true) + "|" + String(r.output).slice(0, 120)); }
catch (e) { out.push("git-err:" + String(e).slice(0, 80)); }
text(JSON.stringify(out));
`)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{"network-explicit-exit:0", "git-search-timed-out:true", "[search timeout"} {
		if !strings.Contains(body, want) {
			t.Errorf("result missing %q: %s", want, body[:min(len(body), 2000)])
		}
	}
}
