package sweet

import (
	"embed"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// HarnessVersion is the version of sweet's embedded Pi harness.
const HarnessVersion = "0.0.3"

// harnessFiles is the harness source, compiled into sweet so the extensions
// travel with the binary. They are written out only to a folder Pi can load
// them from; Pi itself stays untouched and keeps updating on its own.
//
//go:embed harness/extensions/*.ts
var harnessFiles embed.FS

// InstallHarness writes the embedded harness extensions to a folder Pi can
// load with -e and returns their paths in a stable order. Unchanged files
// are left alone so Pi's watcher does not see a reload. SWEET_HARNESS_DIR
// overrides the folder, which tests use to stay out of the real one.
func InstallHarness() ([]string, error) {
	dir := os.Getenv("SWEET_HARNESS_DIR")
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(base, "sweet", "harness")
	}
	return InstallHarnessAt(dir)
}

// InstallHarnessAt writes the embedded harness extensions into dir, which is
// the harness root (the extensions folder is created beneath it). It returns
// the extension paths in a stable order.
func InstallHarnessAt(dir string) ([]string, error) {
	dir = filepath.Join(dir, "extensions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	entries, err := harnessFiles.ReadDir("harness/extensions")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ts") {
			continue
		}
		data, err := harnessFiles.ReadFile("harness/extensions/" + e.Name())
		if err != nil {
			return nil, err
		}
		path := filepath.Join(dir, e.Name())
		if old, err := os.ReadFile(path); err != nil || string(old) != string(data) {
			if err := os.WriteFile(path, data, 0o644); err != nil {
				return nil, err
			}
		}
		paths = append(paths, path)
	}
	// Remove extensions that are no longer embedded, so renamed or retired
	// files do not linger in the user's harness folder.
	embedded := make(map[string]bool, len(paths))
	for _, path := range paths {
		embedded[filepath.Base(path)] = true
	}
	if existing, err := os.ReadDir(dir); err == nil {
		for _, e := range existing {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".ts") || embedded[e.Name()] {
				continue
			}
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return nil, err
			}
		}
	}
	sort.Strings(paths)
	return paths, nil
}

// HarnessArgs is the Pi arguments that load every harness extension. A
// failure to install the harness leaves Pi running without it rather than
// failing the session.
func HarnessArgs() []string {
	paths, err := InstallHarness()
	if err != nil {
		return nil
	}
	return harnessArgsFor(paths)
}

// HarnessArgsAt is HarnessArgs for a harness rooted at dir, so switching to a
// runtime with its own harness directory installs it there without touching
// the process's default harness folder.
func HarnessArgsAt(dir string) []string {
	paths, err := InstallHarnessAt(dir)
	if err != nil {
		return nil
	}
	return harnessArgsFor(paths)
}

func harnessArgsFor(paths []string) []string {
	args := make([]string, 0, len(paths)*2)
	for _, path := range paths {
		args = append(args, "-e", path)
	}
	return args
}
