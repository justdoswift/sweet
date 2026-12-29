package sweet

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHarnessWebFetchSource(t *testing.T) {
	data, err := harnessFiles.ReadFile("harness/extensions/sweet-web-fetch.ts")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"web_fetch", "SWEET_WEB_FETCH", "python3", "urllib.request", "promptGuidelines"} {
		if !strings.Contains(text, want) {
			t.Fatalf("sweet-web-fetch.ts missing %q", want)
		}
	}
}

func TestHarnessWebFetchToolFetchesURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html><body><h1>Doc</h1><p>round half up: 12.5 -> 13</p></body></html>"))
	}))
	defer srv.Close()
	reqs := runToolLayerScript(t, "const r = await tools.web_fetch({url: "+jsonString(srv.URL)+"}); text(JSON.stringify(r));")
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	body, _ := json.Marshal(reqs[1])
	if !strings.Contains(string(body), "round half up") {
		t.Errorf("web_fetch result missing fetched text: %s", string(body)[:min(len(string(body)), 1500)])
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
