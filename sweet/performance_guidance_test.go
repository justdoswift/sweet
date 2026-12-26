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
		"tools.bash({command, background: true})",
		"check them together in one short call",
		"Keep any explicit wait to at most about 20 seconds",
		"Do not repeat a full test suite",
		"-count=1",
		"run the full suite once at the end",
		"Never rerun an unchanged full test or build",
		"For predictable browser flows",
		"batch all remaining predictable clicks/fills/waits",
		"stop when the result proves success",
		"For browser inspection prefer compact page.evaluate JSON/text",
		"screenshot only when canvas/visual layout",
		"Resource-aware execution",
		"/sys/fs/cgroup/memory.max",
		"do not retry the same fan-out",
		"reduce parallelism or run sequentially",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("sweet-progress.ts lost guidance %q", want)
		}
	}
	toolsSource, err := harnessFiles.ReadFile("harness/extensions/sweet-tools.ts")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Never wait with multi-minute sleep",
		"tools.bash({command, background: true})",
		"status_path",
		"log_path",
		"do not wrap long commands in for/while sleep polling loops",
		"When iterating on edits, run only the affected tests/packages",
		"omit -count=1 while iterating",
		"run the full suite once at the end",
		"Never rerun an unchanged full test or build",
		"Before launching parallel builds or test workers",
		"[resource hint]",
		"lower build/test parallelism",
	} {
		if !strings.Contains(string(toolsSource), want) {
			t.Fatalf("sweet-tools.ts lost background-wait guidance %q", want)
		}
	}
	egoBrowser, err := harnessFiles.ReadFile("harness/extensions/ego-browser.ts")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Execution pattern: Round 1 opens or enters the task space",
		"Stop when proved",
		"API card: not Playwright",
		"do not call page.locator, getByRole",
		"prefer page.evaluate returning compact JSON/text",
		"never screenshot after every action",
		"After the first snapshot, execute all predictable actions",
		"Use only ego-browser APIs, never Playwright helpers",
	} {
		if !strings.Contains(string(egoBrowser), want) {
			t.Fatalf("ego-browser.ts lost efficiency guidance %q", want)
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
