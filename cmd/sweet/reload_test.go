package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestReloadArgsReplacesResumeFlagsWithSession(t *testing.T) {
	original := []string{"sweet", "--pi", "/x/pi-bolt/pi", "--continue", "--model", "m1", "--session", "/old.jsonl"}
	got := reloadArgs("/new/sweet", original, "/current.jsonl")
	want := []string{"/new/sweet", "--pi", "/x/pi-bolt/pi", "--model", "m1", "--session", "/current.jsonl"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reloadArgs = %#v, want %#v", got, want)
	}

	got = reloadArgs("/new/sweet", original, "/current.jsonl")
	if strings.Contains(strings.Join(got, " "), "--continue") || strings.Contains(strings.Join(got, " "), "/old.jsonl") {
		t.Fatalf("reloadArgs kept old resume flags: %#v", got)
	}
	// Session flags using the = form are replaced too.
	got = reloadArgs("/new/sweet", []string{"sweet", "--session=/old.jsonl", "--cwd", "/repo"}, "/current.jsonl")
	want = []string{"/new/sweet", "--cwd", "/repo", "--session", "/current.jsonl"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reloadArgs(--session=) = %#v, want %#v", got, want)
	}
	// Without a session file the original args are preserved.
	original = []string{"sweet", "--no-session", "--pi", "/x/pi"}
	got = reloadArgs("/new/sweet", original, "")
	want = []string{"/new/sweet", "--no-session", "--pi", "/x/pi"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reloadArgs(no session) = %#v, want %#v", got, want)
	}
}

func TestReloadSlashPreparesExecForLatestInstalledVersion(t *testing.T) {
	t.Setenv("SWEET_INSTALL_ROOT", t.TempDir())
	root, err := filepath.Abs(os.Getenv("SWEET_INSTALL_ROOT"))
	if err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(root, "versions", "9.9.9", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(binDir, "sweet")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("versions", "9.9.9"), filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}

	oldArgs := os.Args
	os.Args = []string{"sweet", "--pi", "/x/pi-bolt/pi", "--continue"}
	t.Cleanup(func() { os.Args = oldArgs; pendingReload = nil })
	pendingReload = nil

	tui := &tui{sessionFile: "/sessions/current.jsonl"}
	tui.runReloadSlash()
	if pendingReload == nil {
		t.Fatalf("reload request missing; items=%+v", tui.items)
	}
	wantPath := filepath.Join(root, "current", "bin", "sweet")
	if pendingReload.Path != wantPath {
		t.Fatalf("reload path = %q, want %q", pendingReload.Path, wantPath)
	}
	wantArgs := []string{wantPath, "--pi", "/x/pi-bolt/pi", "--session", "/sessions/current.jsonl"}
	if !reflect.DeepEqual(pendingReload.Args, wantArgs) {
		t.Fatalf("reload args = %#v, want %#v", pendingReload.Args, wantArgs)
	}
	if !tui.quit {
		t.Fatal("reload should close the current TUI")
	}
}

func TestReloadSlashRefusesBusyOrCompacting(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*tui)
	}{
		{"busy", func(t *tui) { t.busy = true }},
		{"compacting", func(t *tui) { t.compacting = true }},
		{"switching", func(t *tui) { t.agentSwitching = "sweet-pig" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pendingReload = nil
			defer func() { pendingReload = nil }()
			tui := &tui{}
			tc.setup(tui)
			tui.runReloadSlash()
			if pendingReload != nil || tui.quit {
				t.Fatalf("reload started while %s: request=%+v quit=%v", tc.name, pendingReload, tui.quit)
			}
			if len(tui.items) == 0 || !strings.Contains(tui.items[len(tui.items)-1].text, "请等待当前回合结束后再重载") {
				t.Fatalf("missing busy note: %+v", tui.items)
			}
		})
	}
}

func TestReloadSlashReportsMissingInstall(t *testing.T) {
	t.Setenv("SWEET_INSTALL_ROOT", t.TempDir())
	pendingReload = nil
	defer func() { pendingReload = nil }()
	tui := &tui{}
	tui.runReloadSlash()
	if pendingReload != nil || tui.quit {
		t.Fatalf("reload without install: request=%+v quit=%v", pendingReload, tui.quit)
	}
	if len(tui.items) == 0 || !strings.Contains(tui.items[len(tui.items)-1].text, "未找到已安装的 Sweet") {
		t.Fatalf("missing install note: %+v", tui.items)
	}
}

func TestReloadSlashAlwaysReexecsEvenWhenAlreadyLatest(t *testing.T) {
	t.Setenv("SWEET_INSTALL_ROOT", t.TempDir())
	root, err := filepath.Abs(os.Getenv("SWEET_INSTALL_ROOT"))
	if err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(root, "versions", "9.9.9", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(binDir, "sweet")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("versions", "9.9.9"), filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
	// Make os.Args[0] resolve to the same installed binary as /reload would use.
	oldArgs := os.Args
	os.Args = []string{filepath.Join(root, "current", "bin", "sweet"), "--pi", "/x/pi-bolt/pi"}
	t.Cleanup(func() { os.Args = oldArgs; pendingReload = nil })
	pendingReload = nil

	tui := &tui{sessionFile: "/sessions/current.jsonl"}
	tui.runReloadSlash()
	if pendingReload == nil || !tui.quit {
		t.Fatalf("reload should re-exec even when already latest: request=%+v quit=%v items=%+v", pendingReload, tui.quit, tui.items)
	}
	if pendingReload.Path != filepath.Join(root, "current", "bin", "sweet") {
		t.Fatalf("reload path = %q", pendingReload.Path)
	}
}

func TestReloadCommandIsBuiltin(t *testing.T) {
	found := false
	for _, c := range builtinSlashCommands {
		if c.Name == "reload" && c.Builtin {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("builtinSlashCommands missing /reload")
	}
}
