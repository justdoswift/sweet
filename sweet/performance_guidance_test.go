package sweet

import (
	"strings"
	"testing"
)

func TestHarnessPerformanceGuidance(t *testing.T) {
	data, err := harnessFiles.ReadFile("harness/extensions/sweet-progress.ts")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		"Combine independent read-only checks",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("sweet-progress.ts lost guidance %q", want)
		}
	}
	for _, gone := range []string{
		"Keep context lean on long tasks",
		"Keep private reasoning proportional",
	} {
		if strings.Contains(text, gone) {
			t.Fatalf("sweet-progress.ts still has deferred guidance %q", gone)
		}
	}
}
