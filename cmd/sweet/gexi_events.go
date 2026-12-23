package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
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

// reportGexiEvent tells the Gexi window that Sweet's pane is working, finished
// or waiting. Outside a Gexi pane GEXI_SOCKET/GEXI_PANE are unset and this is
// a no-op.
func reportGexiEvent(kind, message, session string) {
	socket := os.Getenv("GEXI_SOCKET")
	pane := os.Getenv("GEXI_PANE")
	if socket == "" || pane == "" {
		return
	}
	params := map[string]any{"kind": kind, "agent": "sweet", "pane": pane}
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
