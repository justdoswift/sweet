package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// withoutGexiEventsEnv keeps Pi's global gexi-events extension inert for the
// Pi child Sweet drives. Sweet itself reports the pane lifecycle to Gexi, so
// the child does not double-report as Pi.
func withoutGexiEventsEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "GEXI_PANE=") || strings.HasPrefix(kv, "GEXI_SOCKET=") || strings.HasPrefix(kv, "GEXI_INSTANCE=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// callGexiRPC asks the Gexi window for something and waits for its answer, so
// a switch that the window refuses leaves the conversation where it was.
func callGexiRPC(method string, params map[string]any) error {
	socket := os.Getenv("GEXI_SOCKET")
	if socket == "" {
		return fmt.Errorf("不在 Gexi 窗口里")
	}
	conn, err := net.DialTimeout("unix", socket, 500*time.Millisecond)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	id := fmt.Sprintf("sweet-%d-%d", os.Getpid(), time.Now().UnixNano())
	if err := json.NewEncoder(conn).Encode(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return err
	}
	var resp struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(line, &resp) != nil {
		return fmt.Errorf("Gexi 的应答无法解析")
	}
	if resp.Error != "" {
		return fmt.Errorf("%s", resp.Error)
	}
	return nil
}

// currentAgentOverride records a runtime selected inside the TUI with
// /agent-switch, since the process arguments still name the runtime Sweet
// started on.
var currentAgentOverride string

// sweetAgentName is how this Sweet process names itself to Gexi. The
// sweet-pig and sweet-go runtimes launch the same sweet binary with --pi
// pointing at their own runtime, so the binary alone cannot tell them apart.
func sweetAgentName() string {
	if currentAgentOverride != "" {
		return currentAgentOverride
	}
	if name := sweetAgentNameForArgs(os.Args); name != "sweet" {
		return name
	}
	if pi := os.Getenv("SWEET_PI"); pi != "" {
		return sweetAgentNameForPi(pi)
	}
	return "sweet"
}

// sweetAgentNameForArgs reads the runtime from the --pi flag, which every
// wrapper passes explicitly: pig-sweet names the isolated PiG runtime and
// sweet-go names the Go runtime; anything else is plain Sweet.
func sweetAgentNameForArgs(args []string) string {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--pi" && i+1 < len(args):
			return sweetAgentNameForPi(args[i+1])
		case strings.HasPrefix(args[i], "--pi="):
			return sweetAgentNameForPi(strings.TrimPrefix(args[i], "--pi="))
		}
	}
	return "sweet"
}

func sweetAgentNameForPi(pi string) string {
	slash := filepath.ToSlash(pi)
	switch base := filepath.Base(slash); {
	case base == "pig-sweet" || base == "sweet-pig" || strings.Contains(slash, "/sweet-pig/"):
		return "sweet-pig"
	case base == "sweet-go" || strings.Contains(slash, "/sweet-go/"):
		return "sweet-go"
	case base == "sweet-bolt" || strings.Contains(slash, "/sweet-bolt/") || base == "pi-bolt":
		return "sweet-bolt"
	case base == "sweet-blood" || strings.Contains(slash, "/sweet-blood/") || base == "pi-blood-harness" || base == "pi-blood":
		return "sweet-blood"
	}
	return "sweet"
}

// reportGexiEvent tells the Gexi window that Sweet's pane is working, finished
// or waiting. Outside a Gexi pane GEXI_SOCKET/GEXI_PANE are unset and this is
// a no-op.
func reportGexiEvent(kind, message, session string) {
	socket := os.Getenv("GEXI_SOCKET")
	pane := os.Getenv("GEXI_PANE")
	if socket == "" || pane == "" {
		return
	}
	params := map[string]any{"kind": kind, "agent": sweetAgentName(), "pane": pane}
	if message != "" {
		params["message"] = message
	}
	if session != "" {
		params["session"] = session
	}
	go func() {
		conn, err := net.DialTimeout("unix", socket, 300*time.Millisecond)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(1500 * time.Millisecond))
		id := fmt.Sprintf("sweet-%d-%d", os.Getpid(), time.Now().UnixNano())
		_ = json.NewEncoder(conn).Encode(map[string]any{"id": id, "method": "event", "params": params})
		_, _ = bufio.NewReader(conn).ReadBytes('\n')
	}()
}
