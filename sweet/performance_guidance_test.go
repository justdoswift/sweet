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
		"Never wait for a long build",
		"while kill -0",
		"Keep any explicit wait to at most about 20 seconds",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("sweet-progress.ts lost guidance %q", want)
		}
	}
	toolsSource, err := harnessFiles.ReadFile("harness/extensions/sweet-tools.ts")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(toolsSource), "Never wait with multi-minute sleep") {
		t.Fatal("sweet-tools.ts lost background-wait guidance")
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
