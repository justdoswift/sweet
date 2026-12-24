package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPiRuntimeFor(t *testing.T) {
	t.Setenv("SWEET_PI_VERSION", "")
	for _, tc := range []struct{ pi, want string }{
		{"/Applications/Gexi.app/Contents/Resources/bin/pi-rust", piRuntimeRust},
		{"/Applications/Gexi.app/Contents/Resources/bin/sweet-go", piRuntimeSweetGo},
		{"/Users/x/.local/share/sweet/versions/0.0.60/bin/pi", piRuntimeOriginal},
		{"/Users/x/Library/Application Support/Gexi/fx-pi-proxy.sh", piRuntimeFx},
	} {
		if got := piRuntimeFor(tc.pi); got != tc.want {
			t.Errorf("piRuntimeFor(%q) = %q, want %q", tc.pi, got, tc.want)
		}
	}
	t.Setenv("SWEET_PI_VERSION", piRuntimeFx)
	if got := piRuntimeFor("/usr/local/bin/pi"); got != piRuntimeFx {
		t.Errorf("SWEET_PI_VERSION=fx: got %q, want fx", got)
	}
	t.Setenv("SWEET_PI_VERSION", piRuntimeRust)
	if got := piRuntimeFor("/usr/local/bin/pi"); got != piRuntimeRust {
		t.Errorf("SWEET_PI_VERSION=pi-rust: got %q, want pi-rust", got)
	}
	// Gexi names the Go harness in SWEET_PI_VERSION when it falls back to the
	// one on PATH; without this case the run reads as the original pi.
	t.Setenv("SWEET_PI_VERSION", piRuntimeSweetGo)
	if got := piRuntimeFor("/usr/local/bin/pi"); got != piRuntimeSweetGo {
		t.Errorf("SWEET_PI_VERSION=sweet-go: got %q, want sweet-go", got)
	}
	t.Setenv("SWEET_PI_VERSION", piRuntimeOriginal)
	if got := piRuntimeFor("/usr/local/bin/pi"); got != piRuntimeOriginal {
		t.Errorf("SWEET_PI_VERSION=pi: got %q, want pi", got)
	}
}

func TestTraceRecordsPiRuntime(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_LOG_DIR", dir)
	t.Setenv("SWEET_LOG", "1")
	old := sessionPiRuntime
	defer func() { sessionPiRuntime = old }()
	sessionPiRuntime = piRuntimeRust

	tr := newSessionTrace("test")
	if tr == nil {
		t.Fatal("newSessionTrace returned nil")
	}
	tr.close()

	traceData, err := os.ReadFile(tr.Path())
	if err != nil {
		t.Fatal(err)
	}
	start := strings.SplitN(strings.TrimSpace(string(traceData)), "\n", 2)[0]
	if !strings.Contains(start, "\"type\":\"trace_start\"") || !strings.Contains(start, "\"runtime\":\"pi-rust\"") {
		t.Fatalf("trace_start missing runtime pi-rust: %s", start)
	}

	summary, err := os.ReadFile(filepath.Join(dir, "summary.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(summary)), "\n")
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &rec); err != nil {
		t.Fatalf("summary line: %v", err)
	}
	if rec["runtime"] != piRuntimeRust {
		t.Fatalf("summary runtime = %v, want %q", rec["runtime"], piRuntimeRust)
	}
}
