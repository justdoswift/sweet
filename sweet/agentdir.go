package sweet

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

// AgentDir is the directory Sweet keeps its own Pi agent configuration in:
// models.json, settings.json, auth.json and sessions. It is separate from
// Pi's ~/.pi/agent so magpie can manage Sweet's models and settings without
// touching Pi's. SWEET_AGENT_DIR overrides it; Pi's own PI_CODING_AGENT_DIR is
// honored when Sweet's override is unset, which tests and sandboxes use.
func AgentDir() (string, error) {
	for _, key := range []string{"SWEET_AGENT_DIR", "PI_CODING_AGENT_DIR"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return expandAgentDir(v)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".sweet", "agent"), nil
}

func expandAgentDir(dir string) (string, error) {
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(dir, "~"), "/")), nil
	}
	return dir, nil
}

// SeedAgentDir creates Sweet's agent directory and, on first use of the
// default location, copies models.json, settings.json and auth.json from
// Pi's ~/.pi/agent when Sweet has none yet. Existing Sweet files are never
// overwritten, and custom (SWEET_AGENT_DIR / PI_CODING_AGENT_DIR) directories
// are never seeded from the user's real Pi config.
func SeedAgentDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if strings.TrimSpace(os.Getenv("SWEET_AGENT_DIR")) != "" || strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")) != "" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	legacy := filepath.Join(home, ".pi", "agent")
	for _, name := range []string{"models.json", "settings.json", "auth.json"} {
		dst := filepath.Join(dir, name)
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		src := filepath.Join(legacy, name)
		info, err := os.Stat(src)
		if err != nil || info.IsDir() {
			continue
		}
		if err := copyAgentFile(src, dst); err != nil {
			return err
		}
	}
	return nil
}

func copyAgentFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}
