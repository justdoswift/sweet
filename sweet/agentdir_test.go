package sweet

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAgentDirDefaultsToSweetOwnDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SWEET_AGENT_DIR", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	got, err := AgentDir()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".sweet", "agent")
	if got != want {
		t.Fatalf("AgentDir() = %q, want %q", got, want)
	}
}

func TestAgentDirOverrides(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(home, "pi-dir"))
	t.Setenv("SWEET_AGENT_DIR", "")
	if got, _ := AgentDir(); got != filepath.Join(home, "pi-dir") {
		t.Fatalf("PI_CODING_AGENT_DIR not honored: %q", got)
	}
	t.Setenv("SWEET_AGENT_DIR", "~/sweet-dir")
	if got, _ := AgentDir(); got != filepath.Join(home, "sweet-dir") {
		t.Fatalf("SWEET_AGENT_DIR not honored: %q", got)
	}
}

func TestSeedAgentDirCopiesPiConfigOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SWEET_AGENT_DIR", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	legacy := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"models.json":   `{"providers":{"magpie":{}}}`,
		"settings.json": `{"defaultProvider":"magpie"}`,
		"auth.json":     `{"magpie":"key"}`,
		"sessions.txt":  "not copied",
	} {
		if err := os.WriteFile(filepath.Join(legacy, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(home, ".sweet", "agent")
	if err := SeedAgentDir(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"models.json", "settings.json", "auth.json"} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s not seeded: %v", name, err)
		}
		want, _ := os.ReadFile(filepath.Join(legacy, name))
		if string(got) != string(want) {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "sessions.txt")); err == nil {
		t.Fatal("SeedAgentDir copied an unrelated file")
	}
	// Existing Sweet settings are never overwritten by a later seed.
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("sweet-own"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SeedAgentDir(dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "settings.json")); string(got) != "sweet-own" {
		t.Fatalf("seed overwrote Sweet's settings.json: %q", got)
	}
}

func TestSeedAgentDirSkipsCustomDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	legacy := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "models.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	custom := t.TempDir()
	t.Setenv("SWEET_AGENT_DIR", custom)
	if err := SeedAgentDir(custom); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(custom, "models.json")); err == nil {
		t.Fatal("custom agent dir was seeded from the real Pi config")
	}
}
