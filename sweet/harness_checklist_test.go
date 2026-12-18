package sweet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHarnessShipsChecklistExtension(t *testing.T) {
	t.Setenv("SWEET_HARNESS_DIR", t.TempDir())
	paths, err := InstallHarness()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range paths {
		if filepath.Base(p) != "sweet-checklist.ts" {
			continue
		}
		found = true
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		src := string(data)
		for _, want := range []string{`name: "checklist"`, "details: { todos }", "tools.checklist", "sections.sweet_checklist", "in_progress"} {
			if !strings.Contains(src, want) {
				t.Errorf("sweet-checklist.ts missing %q", want)
			}
		}
	}
	if !found {
		t.Fatalf("sweet-checklist.ts not among embedded harness extensions: %v", paths)
	}
}
