package sweet

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodemodeSyntaxGuardBlocksInvalidScriptWithOriginalLine(t *testing.T) {
	t.Setenv("SWEET_HARNESS_VERSION", "0.0.6-beta")
	sentinel := filepath.Join(t.TempDir(), "must-not-run")
	script := "await tools.bash({command: \"touch " + sentinel + "\"});\nconst broken = ;\n"
	reqs := runToolLayerScript(t, script)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	first, _ := json.Marshal(reqs[0])
	if !strings.Contains(string(first), "Codemode script syntax") {
		t.Errorf("candidate prompt missing codemode syntax guidance: %s", string(first)[:min(len(first), 1200)])
	}
	second, _ := json.Marshal(reqs[1])
	if !strings.Contains(string(second), "Codemode script syntax error at line 2") ||
		!strings.Contains(string(second), "No commands or tools were run") {
		t.Errorf("blocked tool result missing precise syntax error: %s", string(second)[:min(len(second), 1800)])
	}
	if _, err := os.Stat(sentinel); err == nil {
		t.Fatal("invalid codemode script executed its first tool call before syntax validation")
	}
}

func TestCodemodeSyntaxGuardAllowsValidScript(t *testing.T) {
	t.Setenv("SWEET_HARNESS_VERSION", "0.0.6-beta")
	script := "const r = await tools.bash({command: \"echo syntax-guard-ok\"}); text(r.output);\n"
	reqs := runToolLayerScript(t, script)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	if !strings.Contains(string(second), "syntax-guard-ok") {
		t.Errorf("valid candidate codemode script did not execute: %s", string(second)[:min(len(second), 1800)])
	}
}
