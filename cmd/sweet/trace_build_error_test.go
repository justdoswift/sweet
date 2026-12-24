package main

import "testing"

// TestCodemodeBuildFailureIsItsOwnBucket pins the split between a script that
// never compiled and one that ran and failed: both are feedback the model can
// fix, but only one says the model could not write valid Go.
func TestCodemodeBuildFailureIsItsOwnBucket(t *testing.T) {
	for _, tc := range []struct{ msg, want string }{
		{"Script failed to build in 0.01s: expected '" + "package" + "', found bt", "script_build_error"},
		{"Script failed before running\n\nScript error: Go toolchain not found", "script_build_error"},
		{"Script failed in 2.10s\n\nScript error: panic: boom", "script_error"},
		{"Script failed\n\nScript error: script timed out after 330000ms", "timeout"},
	} {
		if got := classifyFailure("tool:codemode", tc.msg); got != tc.want {
			t.Errorf("classifyFailure(%q) = %q, want %q", tc.msg, got, tc.want)
		}
	}
}
