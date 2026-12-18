package sweet

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func makeArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type fakeReleaseServer struct {
	srv      *httptest.Server
	archive  []byte
	manifest UpdateManifest
	hits     atomic.Int32
}

func newFakeReleaseServer(t *testing.T, version string, archive []byte) *fakeReleaseServer {
	t.Helper()
	f := &fakeReleaseServer{archive: archive}
	sum := sha256.Sum256(archive)
	f.manifest = UpdateManifest{
		Version: version,
		Size:    int64(len(archive)),
		SHA256:  hex.EncodeToString(sum[:]),
		Notes:   "test notes",
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/update.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(f.manifest)
	})
	mux.HandleFunc("/downloads/sweet.tar.gz", func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		_, _ = w.Write(f.archive)
	})
	f.srv = httptest.NewServer(mux)
	f.manifest.URL = f.srv.URL + "/downloads/sweet.tar.gz"
	t.Cleanup(f.srv.Close)
	return f
}

func TestUpdateInstallsNewVersionAtomically(t *testing.T) {
	archive := makeArchive(t, map[string]string{
		"bin/sweet": "#!/bin/sh\necho sweet 0.2.0\n",
		"bin/pi":    "#!/bin/sh\necho pi\n",
	})
	f := newFakeReleaseServer(t, "0.2.0", archive)
	dir := t.TempDir()
	root := filepath.Join(dir, "install")
	binDir := filepath.Join(dir, "bin")

	res, err := Update(context.Background(), UpdateOptions{
		CurrentVersion: "0.1.0",
		ManifestURL:    f.srv.URL + "/update.json",
		InstallRoot:    root,
		BinDir:         binDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated || !res.Available || res.Current != "0.1.0" || res.Latest != "0.2.0" {
		t.Fatalf("result = %+v", res)
	}
	wantBin := filepath.Join(root, "versions", "0.2.0", "bin", "sweet")
	if res.Path != wantBin {
		t.Errorf("path = %q, want %q", res.Path, wantBin)
	}
	for name, want := range map[string]string{
		wantBin: "#!/bin/sh\necho sweet 0.2.0\n",
		filepath.Join(root, "versions", "0.2.0", "bin", "pi"): "#!/bin/sh\necho pi\n",
	} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatalf("installed file %s: %v", name, err)
		}
		if info.Mode()&0o111 == 0 {
			t.Errorf("%s is not executable: %v", name, info.Mode())
		}
		body, _ := os.ReadFile(name)
		if string(body) != want {
			t.Errorf("%s = %q, want %q", name, body, want)
		}
	}
	current, err := os.Readlink(filepath.Join(root, "current"))
	if err != nil {
		t.Fatal(err)
	}
	if current != filepath.Join("versions", "0.2.0") {
		t.Errorf("current -> %q", current)
	}
	launcher, err := os.Readlink(filepath.Join(binDir, "sweet"))
	if err != nil {
		t.Fatal(err)
	}
	resolved := launcher
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(binDir, resolved)
	}
	if got, want := mustEval(t, resolved), mustEval(t, wantBin); got != want {
		t.Errorf("launcher resolves to %q, want %q", got, want)
	}
	if f.hits.Load() != 1 {
		t.Errorf("downloads = %d, want 1", f.hits.Load())
	}
}

func mustEval(t *testing.T, path string) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUpdateUpToDateAndCheckOnly(t *testing.T) {
	archive := makeArchive(t, map[string]string{"bin/sweet": "new", "bin/pi": "pi"})
	f := newFakeReleaseServer(t, "0.2.0", archive)
	dir := t.TempDir()
	root := filepath.Join(dir, "install")
	binDir := filepath.Join(dir, "bin")
	base := UpdateOptions{ManifestURL: f.srv.URL + "/update.json", InstallRoot: root, BinDir: binDir}

	// Check-only must not download or install anything.
	check := base
	check.CurrentVersion = "0.1.0"
	check.CheckOnly = true
	res, err := Update(context.Background(), check)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Available || res.Updated {
		t.Fatalf("check result = %+v", res)
	}
	if f.hits.Load() != 0 {
		t.Errorf("check downloaded %d archives", f.hits.Load())
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Errorf("check created install root: %v", err)
	}

	// Same version is already up to date.
	same := base
	same.CurrentVersion = "0.2.0"
	res, err = Update(context.Background(), same)
	if err != nil {
		t.Fatal(err)
	}
	if res.Available || res.Updated || res.Latest != "0.2.0" {
		t.Fatalf("same-version result = %+v", res)
	}
	if f.hits.Load() != 0 {
		t.Errorf("up-to-date update downloaded %d archives", f.hits.Load())
	}
}

func TestUpdateRejectsBadChecksumAndKeepsCurrent(t *testing.T) {
	archive := makeArchive(t, map[string]string{"bin/sweet": "new", "bin/pi": "pi"})
	f := newFakeReleaseServer(t, "0.2.0", archive)
	f.manifest.SHA256 = strings.Repeat("0", 64)
	dir := t.TempDir()
	root := filepath.Join(dir, "install")
	binDir := filepath.Join(dir, "bin")
	// Pretend 0.1.0 is already installed and current.
	oldDir := filepath.Join(root, "versions", "0.1.0")
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("versions", "0.1.0"), filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
	_, err := Update(context.Background(), UpdateOptions{
		CurrentVersion: "0.1.0",
		ManifestURL:    f.srv.URL + "/update.json",
		InstallRoot:    root,
		BinDir:         binDir,
	})
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v, want checksum mismatch", err)
	}
	if _, err := os.Stat(filepath.Join(root, "versions", "0.2.0")); !os.IsNotExist(err) {
		t.Errorf("failed update left a 0.2.0 directory: %v", err)
	}
	if got, _ := os.Readlink(filepath.Join(root, "current")); got != filepath.Join("versions", "0.1.0") {
		t.Errorf("current changed to %q", got)
	}
}

func TestExtractArchiveSkipsMacOSMetadata(t *testing.T) {
	archive := makeArchive(t, map[string]string{
		"bin/sweet":            "s",
		"bin/pi":               "p",
		"bin/._sweet":          "appledouble",
		"bin/._pi":             "appledouble",
		".DS_Store":            "finder",
		"__MACOSX/bin/._sweet": "appledouble",
	})
	path := filepath.Join(t.TempDir(), "a.tar.gz")
	if err := os.WriteFile(path, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := extractArchive(path, dest); err != nil {
		t.Fatalf("extractArchive rejected macOS metadata: %v", err)
	}
	for _, metadata := range []string{"bin/._sweet", "bin/._pi", ".DS_Store", "__MACOSX"} {
		if _, err := os.Stat(filepath.Join(dest, metadata)); !os.IsNotExist(err) {
			t.Errorf("metadata entry %q was extracted", metadata)
		}
	}
	for name, want := range map[string]string{"bin/sweet": "s", "bin/pi": "p"} {
		got, err := os.ReadFile(filepath.Join(dest, name))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, err %v", name, got, err)
		}
	}
}

func TestExtractArchiveRejectsUnexpectedOrTraversalEntries(t *testing.T) {
	for _, name := range []string{"../evil", "bin/other", "/bin/sweet"} {
		archive := makeArchive(t, map[string]string{
			"bin/sweet": "s",
			"bin/pi":    "p",
			name:        "bad",
		})
		path := filepath.Join(t.TempDir(), "a.tar.gz")
		if err := os.WriteFile(path, archive, 0o600); err != nil {
			t.Fatal(err)
		}
		dest := t.TempDir()
		if err := extractArchive(path, dest); err == nil {
			t.Errorf("extractArchive accepted entry %q", name)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.1.0", 0},
		{"v0.2.0", "0.10.0", -1},
		{"0.10.0", "0.2.9", 1},
		{"1.0", "0.9.9", 1},
		{"0.2.0-beta.1", "0.2.0", -1},
		{"0.2.0", "0.2.0-beta.1", 1},
	}
	for _, c := range cases {
		got, err := CompareVersions(c.a, c.b)
		if err != nil {
			t.Fatalf("CompareVersions(%q,%q): %v", c.a, c.b, err)
		}
		if got != c.want {
			t.Errorf("CompareVersions(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
	if _, err := CompareVersions("nope", "0.1.0"); err == nil {
		t.Error("invalid version accepted")
	}
}

func TestValidVersion(t *testing.T) {
	for _, v := range []string{"0.1.0", "0.2.0-beta.1", "1.2.3+build"} {
		if !validVersion(v) {
			t.Errorf("validVersion(%q) = false", v)
		}
	}
	for _, v := range []string{"", ".hidden", "../escape", "0.1/2", "a b"} {
		if validVersion(v) {
			t.Errorf("validVersion(%q) = true", v)
		}
	}
}

func TestDefaultPathsHonorEnvironment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SWEET_INSTALL_ROOT", filepath.Join(dir, "root"))
	t.Setenv("SWEET_BIN_DIR", filepath.Join(dir, "bin"))
	if got, err := DefaultInstallRoot(); err != nil || got != filepath.Join(dir, "root") {
		t.Errorf("root = %q, %v", got, err)
	}
	if got, err := DefaultBinDir(); err != nil || got != filepath.Join(dir, "bin") {
		t.Errorf("bin = %q, %v", got, err)
	}
	if got := fmt.Sprint(UpdateRepository); got != "justdoswift/sweet" {
		t.Errorf("repository = %s", got)
	}
}
