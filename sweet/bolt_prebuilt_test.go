package sweet

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveSweetBoltPiUsesVersionAndHarnessHash(t *testing.T) {
	base := t.TempDir()
	original := filepath.Join(base, "pi-bolt", "pi")
	if err := os.MkdirAll(filepath.Dir(original), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(original, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "pi-bolt", "pi-bolt.txt"), []byte("Pi-Bolt 1.7.3 (Pi 1.11.0), arm64, JIT off, built 2026-12-26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ext := filepath.Join(base, "harness", "extensions")
	if err := os.MkdirAll(ext, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ext, "sweet-harness.ts"), []byte("// harness\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hash, err := sweetBoltHarnessHash(filepath.Join(base, "harness"))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "prebuilt", sweetBoltPrebuiltKey("1.7.3", hash))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prebuilt := filepath.Join(dir, "pi")
	if err := os.WriteFile(prebuilt, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(sweetBoltPrebuiltManifest{
		Version: "1.7.3", HarnessHash: hash,
		BaseSize: info.Size(), BaseMtimeNs: info.ModTime().UnixNano(),
		Extensions: []string{"sweet-harness.ts"},
	})
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsSweetBoltPiPath(original) || SweetBoltHarnessDirForPi(original) != filepath.Join(base, "harness") {
		t.Fatal("Pi-Bolt path recognition failed")
	}
	if got := ResolveSweetBoltPi(original); got != prebuilt {
		t.Fatalf("ResolveSweetBoltPi() = %q, want %q", got, prebuilt)
	}
	if err := os.WriteFile(filepath.Join(ext, "sweet-harness.ts"), []byte("// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveSweetBoltPi(original); got != original {
		t.Fatalf("changed harness: got %q, want original %q", got, original)
	}
	if err := os.WriteFile(filepath.Join(ext, "sweet-harness.ts"), []byte("// harness\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveSweetBoltPi(original); got != prebuilt {
		t.Fatalf("restored harness: got %q, want prebuilt %q", got, prebuilt)
	}
	if err := os.WriteFile(filepath.Join(base, "pi-bolt", "pi-bolt.txt"), []byte("Pi-Bolt 1.7.4 (Pi 1.11.0), arm64, JIT off, built 2026-12-27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveSweetBoltPi(original); got != original {
		t.Fatalf("changed version: got %q, want original %q", got, original)
	}
}
