package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// resumeEntry is the subset of a Pi session JSONL line /resume needs to
// describe a saved conversation.
type resumeEntry struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Timestamp json.RawMessage `json:"timestamp"`
	Cwd       string          `json:"cwd"`
	Name      string          `json:"name"`
	Message   *resumeMessage  `json:"message"`
}

type resumeMessage struct {
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	Timestamp json.RawMessage `json:"timestamp"`
}

// resumeSession is one saved Pi session discovered on disk for /resume.
type resumeSession struct {
	Path         string
	ID           string
	Cwd          string
	Name         string
	FirstMessage string
	Messages     int
	Modified     time.Time
}

// parseResumeTime accepts RFC3339 timestamps and millisecond epoch numbers.
func parseResumeTime(raw json.RawMessage) time.Time {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return time.Time{}
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t
		}
		return time.Time{}
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil && n > 0 {
		if n > 1e12 {
			return time.UnixMilli(n)
		}
		return time.Unix(n, 0)
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil && f > 0 {
		if f > 1e12 {
			return time.UnixMilli(int64(f))
		}
		return time.Unix(int64(f), 0)
	}
	return time.Time{}
}

// readResumeSession parses the session header, display name, first user
// message and last activity time from one Pi session file.
func readResumeSession(path string) (resumeSession, bool) {
	f, err := os.Open(path)
	if err != nil {
		return resumeSession{}, false
	}
	defer f.Close()
	info, _ := f.Stat()
	rs := resumeSession{Path: path}
	headerSeen := false
	var lastActivity time.Time
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 32*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var e resumeEntry
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch e.Type {
		case "session":
			if headerSeen {
				continue
			}
			headerSeen = true
			rs.ID = e.ID
			rs.Cwd = e.Cwd
			if t := parseResumeTime(e.Timestamp); !t.IsZero() {
				lastActivity = t
			}
		case "session_info":
			if headerSeen {
				if n := strings.TrimSpace(e.Name); n != "" {
					rs.Name = n
				}
			}
		case "message":
			if !headerSeen || e.Message == nil {
				continue
			}
			rs.Messages++
			if t := parseResumeTime(e.Timestamp); t.After(lastActivity) {
				lastActivity = t
			}
			if t := parseResumeTime(e.Message.Timestamp); t.After(lastActivity) {
				lastActivity = t
			}
			if rs.FirstMessage == "" && e.Message.Role == "user" {
				text, _, _ := sessionTreeParts(e.Message.Content)
				if text = strings.TrimSpace(text); text != "" {
					rs.FirstMessage = text
				}
			}
		}
	}
	if !headerSeen {
		return resumeSession{}, false
	}
	if lastActivity.IsZero() && info != nil {
		lastActivity = info.ModTime()
	}
	rs.Modified = lastActivity
	return rs, true
}

func resumeTitle(s resumeSession) string {
	if s.Name != "" {
		return s.Name
	}
	if p := sessionTreePreview(s.FirstMessage, 56); p != "" {
		return p
	}
	return "（空会话）"
}

func sameSessionPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA == nil && errB == nil && aa == bb {
		return true
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}

// listResumeChoices lists the saved sessions in dir, newest activity first,
// marking the current conversation.
func listResumeChoices(dir, currentFile, currentID string) []sessionChoice {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var sessions []resumeSession
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		if s, ok := readResumeSession(filepath.Join(dir, e.Name())); ok {
			sessions = append(sessions, s)
		}
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		if !sessions[i].Modified.Equal(sessions[j].Modified) {
			return sessions[i].Modified.After(sessions[j].Modified)
		}
		return sessions[i].Path > sessions[j].Path
	})
	var out []sessionChoice
	for _, s := range sessions {
		title := resumeTitle(s)
		label := "[" + s.Modified.Local().Format("01-02 15:04") + "] " + title
		if s.Messages > 0 {
			label += fmt.Sprintf(" · %d 条", s.Messages)
		}
		current := sameSessionPath(s.Path, currentFile) || (currentFile == "" && currentID != "" && s.ID == currentID)
		out = append(out, sessionChoice{
			id:      s.Path,
			text:    title,
			label:   label,
			current: current,
			search:  strings.ToLower(strings.Join([]string{s.Name, s.FirstMessage, s.ID, s.Path}, " ")),
		})
	}
	return out
}

func defaultSessionDir(cwd string) string {
	agent := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR"))
	home, homeErr := os.UserHomeDir()
	if agent == "" {
		if homeErr != nil {
			return ""
		}
		agent = filepath.Join(home, ".pi", "agent")
	} else if homeErr == nil && (agent == "~" || strings.HasPrefix(agent, "~/")) {
		agent = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(agent, "~"), "/"))
	}
	if cwd == "" {
		if wd, err := os.Getwd(); err == nil {
			cwd = wd
		}
	}
	if cwd == "" {
		return ""
	}
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	safe := "--" + strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(strings.TrimLeft(cwd, "/\\")) + "--"
	return filepath.Join(agent, "sessions", safe)
}

func (t *tui) resumeSessionDir() string {
	if t.sessionFile != "" {
		if dir := filepath.Dir(t.sessionFile); dir != "" && dir != "." {
			return dir
		}
	}
	return defaultSessionDir(t.cwd)
}

// runResumeSlash opens the session picker for the current folder. With an
// argument it narrows the list to matching names, IDs or first messages and
// switches immediately when only one session matches.
func (t *tui) runResumeSlash(args string) {
	if t.busy || t.compacting {
		t.addSlashNote("请等待当前回合结束后再恢复会话")
		return
	}
	choices := listResumeChoices(t.resumeSessionDir(), t.sessionFile, t.sessionID)
	if len(choices) == 0 {
		t.addSlashNote("这个文件夹还没有可恢复的历史会话")
		return
	}
	if q := strings.ToLower(strings.TrimSpace(args)); q != "" {
		var matched []sessionChoice
		for _, c := range choices {
			if strings.Contains(c.search, q) || strings.Contains(strings.ToLower(c.label), q) {
				matched = append(matched, c)
			}
		}
		switch len(matched) {
		case 0:
			t.addSlashNote("没有找到匹配的会话：" + strings.TrimSpace(args))
			return
		case 1:
			t.switchResumeChoice(matched[0])
			return
		default:
			choices = matched
		}
	}
	t.openSessionPicker(sessionPickerResume, choices)
}

func (t *tui) switchResumeChoice(c sessionChoice) {
	if c.current {
		t.addSlashNote("已经是当前会话")
		return
	}
	t.callSlash("resume", map[string]any{"type": "switch_session", "sessionPath": c.id}, 30*time.Second, c.text)
}
