package sweet

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// UpdateRepository is the GitHub repository Sweet publishes its releases in.
// It is separate from Gexi: Sweet can ship a new version without Gexi doing
// a release, and Gexi only launches the installed sweet.
const UpdateRepository = "justdoswift/sweet"

// UpdateManifest is the per-platform manifest published beside each release.
type UpdateManifest struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	Notes   string `json:"notes,omitempty"`
}

// UpdateOptions configures Update. Zero values use the published manifest,
// the current user's install root and ~/.local/bin.
type UpdateOptions struct {
	CurrentVersion string
	CheckOnly      bool
	Force          bool
	ManifestURL    string
	InstallRoot    string
	BinDir         string
	HTTP           *http.Client
	Progress       func(string)
}

// UpdateResult reports what Update found and whether it installed anything.
type UpdateResult struct {
	Current   string
	Latest    string
	Available bool
	Updated   bool
	Path      string // new binary path after an update
}

// DefaultUpdateManifestURL is where the newest published release's manifest
// lives. SWEET_UPDATE_MANIFEST overrides it, which tests use so they never
// reach the network.
func DefaultUpdateManifestURL() string {
	return "https://github.com/" + UpdateRepository + "/releases/latest/download/update-" + runtime.GOOS + "-" + runtime.GOARCH + ".json"
}

// DefaultInstallRoot is where releases are unpacked. SWEET_INSTALL_ROOT
// overrides it.
func DefaultInstallRoot() (string, error) {
	if v := os.Getenv("SWEET_INSTALL_ROOT"); v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "sweet"), nil
}

// DefaultBinDir is where the sweet launcher symlink lives. SWEET_BIN_DIR
// overrides it.
func DefaultBinDir() (string, error) {
	if v := os.Getenv("SWEET_BIN_DIR"); v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "bin"), nil
}

// Update checks the release manifest and installs a newer Sweet into its own
// versioned directory. Replacing is atomic from the launcher's point of
// view: the current symlink flips to the new version only after the archive
// is downloaded, checksummed and unpacked. A running process keeps running
// the old binary until it is restarted.
func Update(ctx context.Context, opts UpdateOptions) (UpdateResult, error) {
	res := UpdateResult{Current: opts.CurrentVersion}
	if opts.CurrentVersion == "" {
		opts.CurrentVersion = Version
		res.Current = Version
	}
	if opts.HTTP == nil {
		opts.HTTP = &http.Client{Timeout: 2 * time.Minute}
	}
	if opts.ManifestURL == "" {
		opts.ManifestURL = os.Getenv("SWEET_UPDATE_MANIFEST")
	}
	if opts.ManifestURL == "" {
		opts.ManifestURL = DefaultUpdateManifestURL()
	}
	if opts.Progress == nil {
		opts.Progress = func(string) {}
	}

	opts.Progress("Checking for Sweet updates…")
	m, err := fetchManifest(ctx, opts.HTTP, opts.ManifestURL)
	if err != nil {
		return res, err
	}
	res.Latest = m.Version
	if !validVersion(m.Version) {
		return res, fmt.Errorf("update manifest has an invalid version %q", m.Version)
	}
	cmp, err := CompareVersions(m.Version, opts.CurrentVersion)
	if err != nil {
		return res, err
	}
	res.Available = cmp > 0
	if cmp <= 0 && !opts.Force {
		return res, nil
	}
	if opts.CheckOnly {
		return res, nil
	}
	if m.URL == "" || m.Size <= 0 || len(m.SHA256) != 64 {
		return res, errors.New("update manifest is missing url, size or sha256")
	}

	root := opts.InstallRoot
	if root == "" {
		if root, err = DefaultInstallRoot(); err != nil {
			return res, err
		}
	}
	binDir := opts.BinDir
	if binDir == "" {
		if binDir, err = DefaultBinDir(); err != nil {
			return res, err
		}
	}

	assetURL, err := resolveAssetURL(opts.ManifestURL, m.URL)
	if err != nil {
		return res, err
	}
	tmp, err := os.MkdirTemp("", "sweet-update-*")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(tmp)

	archive := filepath.Join(tmp, "sweet-"+m.Version+".tar.gz")
	opts.Progress(fmt.Sprintf("Downloading Sweet %s…", m.Version))
	if err := downloadArchive(ctx, opts.HTTP, assetURL, archive, m); err != nil {
		return res, err
	}
	opts.Progress("Installing Sweet " + m.Version + "…")
	installed, err := installArchive(archive, root, binDir, m.Version)
	if err != nil {
		return res, err
	}
	res.Updated = true
	res.Path = installed
	return res, nil
}

func fetchManifest(ctx context.Context, client *http.Client, manifestURL string) (UpdateManifest, error) {
	var m UpdateManifest
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return m, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return m, fmt.Errorf("reading the update manifest: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return m, fmt.Errorf("reading the update manifest: %s (no Sweet build is published for %s-%s)", resp.Status, runtime.GOOS, runtime.GOARCH)
	}
	if resp.StatusCode != http.StatusOK {
		return m, fmt.Errorf("reading the update manifest: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return m, fmt.Errorf("reading the update manifest: %w", err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("reading the update manifest: %w", err)
	}
	return m, nil
}

func resolveAssetURL(manifestURL, asset string) (string, error) {
	u, err := url.Parse(asset)
	if err != nil {
		return "", fmt.Errorf("update manifest has an invalid url: %w", err)
	}
	if u.IsAbs() {
		return asset, nil
	}
	base, err := url.Parse(manifestURL)
	if err != nil {
		return "", err
	}
	return base.ResolveReference(u).String(), nil
}

func downloadArchive(ctx context.Context, client *http.Client, assetURL, dest string, m UpdateManifest) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("downloading Sweet %s: %w", m.Version, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading Sweet %s: %s", m.Version, resp.Status)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	written, err := io.Copy(io.MultiWriter(f, h), resp.Body)
	if err != nil {
		return fmt.Errorf("downloading Sweet %s: %w", m.Version, err)
	}
	if err := f.Close(); err != nil {
		return err
	}
	if written != m.Size {
		return fmt.Errorf("Sweet %s archive is %d bytes, want %d", m.Version, written, m.Size)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, m.SHA256) {
		return fmt.Errorf("Sweet %s archive checksum mismatch", m.Version)
	}
	return nil
}

// installArchive unpacks the release into versions/<version> and then flips
// current and the launcher symlink. Nothing visible changes until the whole
// archive has unpacked successfully.
func installArchive(archive, root, binDir, version string) (string, error) {
	if !validVersion(version) {
		return "", fmt.Errorf("invalid version %q", version)
	}
	versions := filepath.Join(root, "versions")
	if err := os.MkdirAll(versions, 0o755); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(versions, ".stage-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	if err := os.Chmod(stage, 0o755); err != nil {
		return "", err
	}
	if err := extractArchive(archive, stage); err != nil {
		return "", err
	}
	final := filepath.Join(versions, version)
	if err := os.RemoveAll(final); err != nil {
		return "", err
	}
	if err := os.Rename(stage, final); err != nil {
		return "", fmt.Errorf("installing Sweet %s: %w", version, err)
	}

	current := filepath.Join(root, "current")
	tmpLink := filepath.Join(root, ".current-"+strconv.FormatInt(time.Now().UnixNano(), 10))
	if err := os.Symlink(filepath.Join("versions", version), tmpLink); err != nil {
		return "", err
	}
	if err := os.Rename(tmpLink, current); err != nil {
		os.Remove(tmpLink)
		return "", err
	}

	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}
	launcher := filepath.Join(binDir, "sweet")
	target := filepath.Join(root, "current", "bin", "sweet")
	if info, err := os.Lstat(launcher); err == nil {
		if info.Mode()&os.ModeSymlink == 0 {
			return filepath.Join(final, "bin", "sweet"), fmt.Errorf("%s already exists and is not a symlink; add %s to PATH instead", launcher, filepath.Join(root, "current", "bin"))
		}
		if err := os.Remove(launcher); err != nil {
			return "", err
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	rel, err := filepath.Rel(binDir, target)
	if err != nil {
		rel = target
	}
	if err := os.Symlink(rel, launcher); err != nil {
		return "", err
	}
	return filepath.Join(final, "bin", "sweet"), nil
}

// isArchiveMetadata reports entries macOS's tar adds for Finder metadata and
// extended attributes: AppleDouble files (bin/._sweet, bin/._pi), a
// .DS_Store, or the __MACOSX folder. They hold no program data and must not
// fail an otherwise valid release archive.
func isArchiveMetadata(name string) bool {
	if name == "__MACOSX" || strings.HasPrefix(name, "__MACOSX/") {
		return true
	}
	base := path.Base(name)
	return base == ".DS_Store" || strings.HasPrefix(base, "._")
}

func extractArchive(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("reading Sweet archive: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	gotSweet, gotPi := false, false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("reading Sweet archive: %w", err)
		}
		name := path.Clean(hdr.Name)
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if isArchiveMetadata(name) {
			continue
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return fmt.Errorf("Sweet archive has an unsupported entry %q", hdr.Name)
		}
		if name != "bin/sweet" && name != "bin/pi" {
			return fmt.Errorf("Sweet archive has an unexpected entry %q", hdr.Name)
		}
		out := filepath.Join(dest, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		w, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, io.LimitReader(tr, 512<<20)); err != nil {
			w.Close()
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		if err := os.Chmod(out, 0o755); err != nil {
			return err
		}
		if name == "bin/sweet" {
			gotSweet = true
		} else {
			gotPi = true
		}
	}
	if !gotSweet || !gotPi {
		return errors.New("Sweet archive is missing bin/sweet or bin/pi")
	}
	return nil
}

// validVersion keeps a manifest version safe to use as a directory name.
func validVersion(v string) bool {
	if v == "" || strings.HasPrefix(v, ".") {
		return false
	}
	for _, r := range v {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '+' || r == '_' {
			continue
		}
		return false
	}
	return true
}

// CompareVersions compares two dotted versions numerically, ignoring a
// leading v. A pre-release sorts below the same version without one. It
// returns -1, 0 or 1 for a below, equal to or above b.
func CompareVersions(a, b string) (int, error) {
	an, apre, err := parseVersion(a)
	if err != nil {
		return 0, err
	}
	bn, bpre, err := parseVersion(b)
	if err != nil {
		return 0, err
	}
	for i := 0; i < len(an) || i < len(bn); i++ {
		var x, y int
		if i < len(an) {
			x = an[i]
		}
		if i < len(bn) {
			y = bn[i]
		}
		if x < y {
			return -1, nil
		}
		if x > y {
			return 1, nil
		}
	}
	if apre == bpre {
		return 0, nil
	}
	if apre == "" {
		return 1, nil
	}
	if bpre == "" {
		return -1, nil
	}
	if apre < bpre {
		return -1, nil
	}
	return 1, nil
}

func parseVersion(v string) ([]int, string, error) {
	orig := v
	v = strings.TrimSpace(strings.TrimPrefix(v, "v"))
	if v == "" {
		return nil, "", fmt.Errorf("invalid version %q", orig)
	}
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	pre := ""
	if i := strings.IndexByte(v, '-'); i >= 0 {
		pre = v[i+1:]
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	nums := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, "", fmt.Errorf("invalid version %q", orig)
		}
		nums[i] = n
	}
	return nums, pre, nil
}
