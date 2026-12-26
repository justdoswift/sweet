package sweet

import (
	"strings"
	"testing"
)

func TestHarnessProblemSolvingProtocolAndSnapshotTool(t *testing.T) {
	data, err := harnessFiles.ReadFile("harness/extensions/sweet-problem-solving.ts")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		"General problem-solving protocol",
		"before forming conclusions",
		"direct evidence",
		"smallest concrete reproduction",
		"smallest coherent correct fix",
		"registerTool",
		"workspace_snapshot",
		"Read-only compact snapshot",
		"before_agent_start",
		"sweet_problem_solving",
		"Finishing checks",
		"sweet_finishing",
		"mechanically check each one against the deliverable",
		"test invariants and negative cases",
		"byte-for-byte when preservation is required",
		"Do not rely on a single example",
		"second independent view",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("sweet-problem-solving.ts missing %q", want)
		}
	}
	for _, gone := range []string{
		"Already compacted",
		"Sweet terminal",
	} {
		if strings.Contains(text, gone) {
			t.Fatalf("sweet-problem-solving.ts must stay generic, found %q", gone)
		}
	}
}
