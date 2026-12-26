package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/justdoswift/sweet/sweet"
)

// reloadRequest is the executable and argv prepared by /reload after the TUI
// restores the terminal and closes the old Pi process.
type reloadRequest struct {
	Path string
	Args []string
}

// pendingReload is set by /reload and consumed by main after runREPL returns.
var pendingReload *reloadRequest

// reloadExecutable returns the latest installed Sweet binary through the
// install root's current symlink, or "" when it is not installed.
func reloadExecutable() string {
	root, err := sweet.DefaultInstallRoot()
	if err != nil || root == "" {
		return ""
	}
	exe := filepath.Join(root, "current", "bin", "sweet")
	info, err := os.Stat(exe)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return ""
	}
	return exe
}

// sameExecutable reports whether two paths resolve to the same file.
func sameExecutable(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ra, err := filepath.EvalSymlinks(a)
	if err != nil {
		ra = a
	}
	rb, err := filepath.EvalSymlinks(b)
	if err != nil {
		rb = b
	}
	ia, err := os.Stat(ra)
	if err != nil {
		return false
	}
	ib, err := os.Stat(rb)
	if err != nil {
		return false
	}
	return os.SameFile(ia, ib)
}

// reloadArgs builds the argv for the reloaded binary: the original flags are
// kept (including --pi for sweet-bolt), and resume flags are replaced by an
// exact --session path so the same conversation reopens.
func reloadArgs(path string, original []string, sessionFile string) []string {
	args := []string{path}
	if len(original) > 1 {
		rest := original[1:]
		if strings.TrimSpace(sessionFile) == "" {
			args = append(args, rest...)
			return args
		}
		for i := 0; i < len(rest); i++ {
			arg := rest[i]
			switch {
			case arg == "--":
				args = append(args, rest[i:]...)
				i = len(rest)
			case arg == "--continue" || arg == "-continue" || arg == "-c" || arg == "--c":
				continue
			case arg == "--session" || arg == "-session":
				if i+1 < len(rest) {
					i++
				}
				continue
			case strings.HasPrefix(arg, "--session=") || strings.HasPrefix(arg, "-session="):
				continue
			default:
				args = append(args, arg)
			}
		}
	}
	if strings.TrimSpace(sessionFile) != "" {
		args = append(args, "--session", sessionFile)
	}
	return args
}

// runReloadSlash restarts Sweet on the latest installed version while keeping
// the current conversation.
func (t *tui) runReloadSlash() {
	if t.busy || t.compacting || t.agentSwitching != "" {
		t.addSlashNote("请等待当前回合结束后再重载")
		return
	}
	exe := reloadExecutable()
	if exe == "" {
		t.addSlashNote("未找到已安装的 Sweet，无法重载")
		return
	}
	current, err := os.Executable()
	if err != nil {
		current = ""
	}
	if sameExecutable(current, exe) {
		t.addSlashNote("已是最新版本：sweet " + sweet.Version)
		return
	}
	pendingReload = &reloadRequest{Path: exe, Args: reloadArgs(exe, os.Args, t.sessionFile)}
	t.quit = true
}
