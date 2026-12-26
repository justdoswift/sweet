package sweet

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// SweetBoltHome is the canonical Sweet-Bolt installation root. TUI and Sweet
// App share it: harness lives in <home>/harness and Pi-Bolt lives in
// <home>/pi-bolt.
func SweetBoltHome() string {
	if v := strings.TrimSpace(os.Getenv("SWEET_BOLT_HOME")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "share", "sweet-bolt")
}

// IsSweetBoltPiPath reports whether pi looks like <root>/pi-bolt/pi.
func IsSweetBoltPiPath(pi string) bool {
	_, ok := sweetBoltBaseFromPi(pi)
	return ok
}

func sweetBoltBaseFromPi(pi string) (string, bool) {
	if strings.TrimSpace(pi) == "" {
		return "", false
	}
	clean := filepath.Clean(pi)
	if filepath.Base(clean) != "pi" || filepath.Base(filepath.Dir(clean)) != "pi-bolt" {
		return "", false
	}
	base := filepath.Dir(filepath.Dir(clean))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "", false
	}
	return base, true
}

// SweetBoltHarnessDirForPi is the canonical harness root for a Pi-Bolt path.
func SweetBoltHarnessDirForPi(pi string) string {
	base, ok := sweetBoltBaseFromPi(pi)
	if !ok {
		return ""
	}
	return filepath.Join(base, "harness")
}

type sweetBoltPrebuiltManifest struct {
	Version     string   `json:"version"`
	HarnessHash string   `json:"harness_hash"`
	BaseSize    int64    `json:"base_size"`
	BaseMtimeNs int64    `json:"base_mtime_ns"`
	Extensions  []string `json:"extensions,omitempty"`
	BuiltAt     string   `json:"built_at,omitempty"`
}

func sweetBoltHarnessHash(harnessRoot string) (string, error) {
	extDir := filepath.Join(harnessRoot, "extensions")
	entries, err := os.ReadDir(extDir)
	if err != nil {
		return "", err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ts") {
			continue
		}
		names = append(names, e.Name())
	}
	if len(names) == 0 {
		return "", errors.New("no harness extensions")
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(extDir, name))
		if err != nil {
			return "", err
		}
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sweetBoltHarnessExtensions(harnessRoot string) []string {
	entries, err := os.ReadDir(filepath.Join(harnessRoot, "extensions"))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".ts") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

func sweetBoltVersion(originalPi string) string {
	data, err := os.ReadFile(filepath.Join(filepath.Dir(originalPi), "pi-bolt.txt"))
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(data))
	if len(fields) >= 2 && fields[0] == "Pi-Bolt" {
		return fields[1]
	}
	return ""
}

func sweetBoltPrebuiltKey(version, hash string) string {
	short := hash
	if len(short) > 16 {
		short = short[:16]
	}
	return version + "-" + short
}

func sweetBoltPrebuiltPath(base, originalPi string) string {
	info, err := os.Stat(originalPi)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return ""
	}
	version := sweetBoltVersion(originalPi)
	if version == "" {
		return ""
	}
	hash, err := sweetBoltHarnessHash(filepath.Join(base, "harness"))
	if err != nil {
		return ""
	}
	dir := filepath.Join(base, "prebuilt", sweetBoltPrebuiltKey(version, hash))
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return ""
	}
	var m sweetBoltPrebuiltManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	if m.Version != version || m.HarnessHash != hash || m.BaseSize != info.Size() || m.BaseMtimeNs != info.ModTime().UnixNano() {
		return ""
	}
	bin := filepath.Join(dir, "pi")
	binInfo, err := os.Stat(bin)
	if err != nil || binInfo.IsDir() || binInfo.Mode()&0o111 == 0 {
		return ""
	}
	return bin
}

// ResolveSweetBoltPi returns the valid precompiled Pi-Bolt binary for the
// canonical harness, or the original Pi-Bolt when the cache is missing/stale.
func ResolveSweetBoltPi(pi string) string {
	base, ok := sweetBoltBaseFromPi(pi)
	if !ok {
		return pi
	}
	if p := sweetBoltPrebuiltPath(base, pi); p != "" {
		return p
	}
	return pi
}

func sweetBoltPrebuildFailedRecently(base, key string) bool {
	marker := filepath.Join(base, "prebuilt", ".failed-"+key)
	info, err := os.Stat(marker)
	return err == nil && time.Since(info.ModTime()) < time.Hour
}

// MaybeStartSweetBoltPrebuild starts one detached rebuild when the cache is
// missing or stale. The caller keeps using the original Pi-Bolt meanwhile.
func MaybeStartSweetBoltPrebuild(pi string) {
	if os.Getenv("SWEET_BOLT_NO_PRECOMPILE") == "1" {
		return
	}
	base, ok := sweetBoltBaseFromPi(pi)
	if !ok || sweetBoltPrebuiltPath(base, pi) != "" {
		return
	}
	info, err := os.Stat(pi)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return
	}
	version := sweetBoltVersion(pi)
	hash, err := sweetBoltHarnessHash(filepath.Join(base, "harness"))
	if err != nil || version == "" {
		return
	}
	if sweetBoltPrebuildFailedRecently(base, sweetBoltPrebuiltKey(version, hash)) {
		return
	}
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return
	}
	cmd := exec.Command(exe, "--prebuild-bolt")
	cmd.Env = withEnvValue(os.Environ(), "SWEET_BOLT_HOME", base)
	cmd.Stdin = nil
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return
	}
	_ = cmd.Process.Release()
}

func withEnvValue(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, prefix) {
			out = append(out, kv)
		}
	}
	return append(out, prefix+value)
}

func sweetBoltTail(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 2000 {
		s = s[len(s)-2000:]
	}
	return s
}

// PrebuildSweetBolt compiles the canonical Sweet harness into a cached
// Pi-Bolt binary at <home>/prebuilt/<version>-<harness-hash>. It is safe to
// call when the cache is already current.
func PrebuildSweetBolt() error {
	base := SweetBoltHome()
	if base == "" {
		return errors.New("sweet-bolt home is unavailable")
	}
	original := filepath.Join(base, "pi-bolt", "pi")
	info, err := os.Stat(original)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return fmt.Errorf("pi-bolt executable not found: %s", original)
	}
	version := sweetBoltVersion(original)
	if version == "" {
		return errors.New("pi-bolt version file not found")
	}
	harnessRoot := filepath.Join(base, "harness")
	extDir := filepath.Join(harnessRoot, "extensions")
	hash, err := sweetBoltHarnessHash(harnessRoot)
	if err != nil {
		return err
	}
	key := sweetBoltPrebuiltKey(version, hash)
	prebuiltRoot := filepath.Join(base, "prebuilt")
	if err := os.MkdirAll(prebuiltRoot, 0o755); err != nil {
		return err
	}
	finalDir := filepath.Join(prebuiltRoot, key)
	if sweetBoltPrebuiltPath(base, original) != "" {
		return nil
	}
	failMarker := filepath.Join(prebuiltRoot, ".failed-"+key)
	if sweetBoltPrebuildFailedRecently(base, key) {
		return nil
	}
	lock := filepath.Join(prebuiltRoot, ".build.lock")
	lockFile, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return nil // another build is already running
	}
	_ = lockFile.Close()
	defer os.Remove(lock)

	recordFailure := func(msg string) {
		_ = os.WriteFile(failMarker, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"+msg+"\n"), 0o644)
	}
	staging, err := os.MkdirTemp(prebuiltRoot, ".build-")
	if err != nil {
		return err
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(staging)
		}
	}()
	agentDir, err := os.MkdirTemp("", "sweet-bolt-prebuild-agent-")
	if err != nil {
		recordFailure(err.Error())
		return err
	}
	defer os.RemoveAll(agentDir)
	settings, _ := json.Marshal(map[string]any{"extensions": []string{extDir}})
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), settings, 0o644); err != nil {
		recordFailure(err.Error())
		return err
	}
	cmd := exec.Command(original, "compile", "--out", staging)
	cmd.Dir = agentDir
	cmd.Env = withEnvValue(os.Environ(), "PI_CODING_AGENT_DIR", agentDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := fmt.Sprintf("pi-bolt compile: %v: %s", err, sweetBoltTail(out))
		recordFailure(msg)
		return errors.New(msg)
	}
	bin := filepath.Join(staging, "pi")
	binInfo, err := os.Stat(bin)
	if err != nil || binInfo.IsDir() || binInfo.Mode()&0o111 == 0 {
		msg := fmt.Sprintf("pi-bolt compile produced no executable at %s", bin)
		recordFailure(msg)
		return errors.New(msg)
	}
	baseInfo, err := os.Stat(original)
	if err != nil {
		recordFailure(err.Error())
		return err
	}
	m := sweetBoltPrebuiltManifest{
		Version:     version,
		HarnessHash: hash,
		BaseSize:    baseInfo.Size(),
		BaseMtimeNs: baseInfo.ModTime().UnixNano(),
		Extensions:  sweetBoltHarnessExtensions(harnessRoot),
		BuiltAt:     time.Now().UTC().Format(time.RFC3339),
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(staging, "manifest.json"), raw, 0o644); err != nil {
		recordFailure(err.Error())
		return err
	}
	if _, err := os.Stat(finalDir); err == nil {
		_ = os.RemoveAll(staging)
		_ = os.Remove(failMarker)
		success = true
		return nil
	}
	if err := os.Rename(staging, finalDir); err != nil {
		recordFailure(err.Error())
		return err
	}
	success = true
	_ = os.Remove(failMarker)
	// Retire older prebuilt directories after a successful build.
	if entries, err := os.ReadDir(prebuiltRoot); err == nil {
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Name() == key {
				continue
			}
			_ = os.RemoveAll(filepath.Join(prebuiltRoot, e.Name()))
		}
	}
	return nil
}
