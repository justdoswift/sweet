package main

import (
	"os"
	"path/filepath"
	"testing"
)

// writeExec creates an executable stand-in for a runtime in dir.
func writeExec(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// Each launcher directory ships a different runtime, and that is what decides
// which agent the plain command runs: sweet -> sweet-go, sweet-pi -> pi,
// sweet-pi-rust -> pi-rust. None of them sets an environment variable.
func TestResolvePiInFollowsTheLauncherDirectory(t *testing.T) {
	t.Setenv("SWEET_PI", "")
	cases := []struct {
		launcher string
		ships    []string
		want     string
	}{
		{"sweet-go", []string{"sweet-go"}, "sweet-go"},
		{"sweet-pi", []string{"pi", "pi-rust"}, "pi"},
		{"sweet-pi-rust", []string{"pi-rust"}, "pi-rust"},
		// An older versioned directory ships both; the Go harness wins.
		{"0.0.63", []string{"pi", "pi-rust", "sweet-go"}, "sweet-go"},
	}
	for _, tc := range cases {
		t.Run(tc.launcher, func(t *testing.T) {
			dir := t.TempDir()
			var want string
			for _, name := range tc.ships {
				if name == tc.want {
					want = writeExec(t, dir, name)
					continue
				}
				writeExec(t, dir, name)
			}
			if got := resolvePiIn(dir, ""); got != want {
				t.Fatalf("resolvePiIn(%s) = %q, want %q", tc.launcher, got, want)
			}
		})
	}
}

// An explicit selection keeps working from any directory, so a launcher can
// still pin its runtime through SWEET_PI_VERSION.
func TestResolvePiInHonoursSelection(t *testing.T) {
	t.Setenv("SWEET_PI", "")
	dir := t.TempDir()
	writeExec(t, dir, "pi")
	writeExec(t, dir, "pi-rust")
	want := writeExec(t, dir, "sweet-go")
	if got := resolvePiIn(dir, "sweet-go"); got != want {
		t.Fatalf("resolvePiIn with selection sweet-go = %q, want %q", got, want)
	}
	wantRust := filepath.Join(dir, "pi-rust")
	if got := resolvePiIn(dir, "pi-rust"); got != wantRust {
		t.Fatalf("resolvePiIn with selection pi-rust = %q, want %q", got, wantRust)
	}
	// A selection that is not installed falls back to its own name on PATH
	// rather than silently running a different agent.
	if got := resolvePiIn(t.TempDir(), "pi-rust"); got != "pi-rust" {
		t.Fatalf("resolvePiIn with a missing selection = %q, want the name pi-rust", got)
	}
}
