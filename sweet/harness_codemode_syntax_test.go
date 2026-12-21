package sweet

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodemodeSyntaxGuardBlocksInvalidScriptWithOriginalLine(t *testing.T) {
	sentinel := filepath.Join(t.TempDir(), "must-not-run")
	script := "await tools.bash({command: \"touch " + sentinel + "\"});\nconst broken = ;\n"
	reqs := runToolLayerScript(t, script)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	first, _ := json.Marshal(reqs[0])
	for _, want := range []string{"Codemode script syntax", "top-level await works", "top-level return is not allowed", "no Node.js built-ins or browser timers", "setTimeout", "Variables do not persist", "tools.write", "Before tools.edit"} {
		if !strings.Contains(string(first), want) {
			t.Errorf("stable prompt missing codemode guidance %q: %s", want, string(first)[:min(len(first), 1200)])
		}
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
	script := "const r = await tools.bash({command: \"echo syntax-guard-ok\"}); text(r.output);\n"
	reqs := runToolLayerScript(t, script)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	if !strings.Contains(string(second), "syntax-guard-ok") {
		t.Errorf("valid codemode script did not execute: %s", string(second)[:min(len(second), 1800)])
	}
}

func TestCodemodeTemplateRepair(t *testing.T) {
	bt := string(rune(96))
	cases := []struct {
		name       string
		script     string
		blocked    bool
		wantOutput string
	}{
		{
			name:       "single template with inline code backticks",
			script:     "const s = " + bt + "use " + bt + "code" + bt + " here" + bt + "; text(s);\n",
			wantOutput: "use " + bt + "code" + bt + " here",
		},
		{
			name:       "multiple backtick pairs in one template",
			script:     "const s = " + bt + "a " + bt + "b" + bt + " and " + bt + "c" + bt + " d" + bt + "; text(s);\n",
			wantOutput: "a " + bt + "b" + bt + " and " + bt + "c" + bt + " d",
		},
		{
			name:       "literal shell interpolation in template is escaped",
			script:     "const s = " + bt + "#!/bin/bash\necho variant=$" + "{variant}" + bt + "; text(s);\n",
			wantOutput: "echo variant=$" + "{variant}",
		},
		{
			name:       "literal interpolation marker syntax error is repaired",
			script:     "const s = " + bt + "path=$" + "{...}" + bt + "; text(s);\n",
			wantOutput: "path=$" + "{...}",
		},
		{
			name:       "valid interpolation is untouched",
			script:     "const n = 2; const s = " + bt + "n=$" + "{n + 1}" + bt + "; text(s);\n",
			wantOutput: "n=3",
		},
		{
			name:       "declared simple interpolation stays dynamic",
			script:     "const variant = \"f\"; const s = " + bt + "variant=$" + "{variant}" + bt + "; text(s);\n",
			wantOutput: "variant=f",
		},
		{
			name:    "non-backtick syntax error stays blocked",
			script:  "const broken = ; text(\"must-not-run\");\n",
			blocked: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reqs := runToolLayerScript(t, tc.script)
			if len(reqs) < 2 {
				t.Fatalf("requests = %d, want at least 2", len(reqs))
			}
			second, _ := json.Marshal(reqs[1])
			body := string(second)
			if tc.blocked {
				for _, want := range []string{"Codemode script syntax error", "No commands or tools were run"} {
					if !strings.Contains(body, want) {
						t.Errorf("blocked result missing %q: %s", want, body[:min(len(body), 2000)])
					}
				}
				return
			}
			if strings.Contains(body, "No commands or tools were run") {
				t.Errorf("script was blocked unexpectedly: %s", body[:min(len(body), 2000)])
			}
			if tc.wantOutput != "" && !strings.Contains(body, tc.wantOutput) {
				t.Errorf("repaired/running script missing output %q: %s", tc.wantOutput, body[:min(len(body), 2000)])
			}
		})
	}
}

func TestCodemodeTemplateBacktickDiagnosis(t *testing.T) {
	bt := string(rune(96))
	script := "const s = " + bt + "oops;\ntext(s);\n"
	reqs := runToolLayerScript(t, script)
	if len(reqs) < 2 {
		t.Fatalf("requests = %d, want at least 2", len(reqs))
	}
	second, _ := json.Marshal(reqs[1])
	body := string(second)
	for _, want := range []string{"Codemode script syntax error at line", "Likely cause:", "No commands or tools were run"} {
		if !strings.Contains(body, want) {
			t.Errorf("syntax diagnosis missing %q: %s", want, body[:min(len(body), 2000)])
		}
	}
}
