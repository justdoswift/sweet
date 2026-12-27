package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeLazySession(t *testing.T, turns, textBytes int) (string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	var b strings.Builder
	b.WriteString("{\"type\":\"session\",\"version\":3,\"id\":\"s1\",\"timestamp\":\"2026-12-27T00:00:00Z\",\"cwd\":\"/tmp\"}\n")
	pad := strings.Repeat("x", textBytes)
	parent := "null"
	last := ""
	for i := 0; i < turns; i++ {
		uid := fmt.Sprintf("u%d", i)
		aid := fmt.Sprintf("a%d", i)
		cid := fmt.Sprintf("call-%d", i)
		tid := fmt.Sprintf("t%d", i)
		fid := fmt.Sprintf("f%d", i)
		fmt.Fprintf(&b, "{\"type\":\"message\",\"id\":\"%s\",\"parentId\":%s,\"message\":{\"role\":\"user\",\"content\":\"question %d\"}}\n", uid, parent, i)
		fmt.Fprintf(&b, "{\"type\":\"message\",\"id\":\"%s\",\"parentId\":\"%s\",\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"answer %d %s\"},{\"type\":\"toolCall\",\"id\":\"%s\",\"name\":\"bash\",\"arguments\":{\"command\":\"echo %d\"}}],\"stopReason\":\"toolUse\"}}\n", aid, uid, i, pad, cid, i)
		fmt.Fprintf(&b, "{\"type\":\"message\",\"id\":\"%s\",\"parentId\":\"%s\",\"message\":{\"role\":\"toolResult\",\"toolCallId\":\"%s\",\"toolName\":\"bash\",\"content\":\"result %d %s\",\"isError\":false}}\n", tid, aid, cid, i, pad)
		fmt.Fprintf(&b, "{\"type\":\"message\",\"id\":\"%s\",\"parentId\":\"%s\",\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"done %d\"}],\"stopReason\":\"stop\"}}\n", fid, tid, i)
		last = fid
		parent = fmt.Sprintf("%q", fid)
	}
	fmt.Fprintf(&b, "{\"type\":\"message\",\"id\":\"branch1\",\"parentId\":\"u0\",\"message\":{\"role\":\"user\",\"content\":\"abandoned branch\"}}\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, last
}

func TestLazyHistoryLoadsRecentAndPrependsOlder(t *testing.T) {
	path, leaf := writeLazySession(t, 20, 64)
	view := &tui{width: 80, height: 24, model: "m"}
	defer view.resetTranscriptMemory()
	if !view.loadSessionFileHistory(path, leaf) {
		t.Fatal("loadSessionFileHistory returned false")
	}
	if view.historyLoader == nil {
		t.Fatal("expected older history to remain unloaded")
	}
	if len(view.items) >= 80 {
		t.Fatalf("initial load built %d items, expected only the recent chunk", len(view.items))
	}
	for _, it := range view.items {
		if strings.Contains(it.text, "question 0") || strings.Contains(it.text, "done 0") {
			t.Fatal("initial load included the oldest turn")
		}
	}
	for view.historyLoader != nil {
		if !view.loadOlderHistory() {
			t.Fatal("loadOlderHistory returned false")
		}
	}
	var joined []string
	for _, it := range view.items {
		if it.kind == itemUser || it.kind == itemAssistant {
			joined = append(joined, it.text)
		}
	}
	all := strings.Join(joined, "\n")
	for i := 0; i < 20; i++ {
		q := fmt.Sprintf("question %d", i)
		d := fmt.Sprintf("done %d", i)
		if !strings.Contains(all, q) || !strings.Contains(all, d) {
			t.Fatalf("missing turn %d after loading all chunks", i)
		}
	}
	if strings.Contains(all, "abandoned branch") {
		t.Fatal("lazy loader included an abandoned branch")
	}
	if strings.Index(all, "question 0") > strings.Index(all, "question 19") {
		t.Fatal("older history was not prepended in order")
	}
	for _, it := range view.items {
		if it.kind == itemToolGroup {
			for _, tool := range it.tools {
				if tool.running {
					t.Fatalf("tool %s stayed running after loading its result", tool.name)
				}
			}
		}
	}
}

func TestLazyHistoryLoadsAtEightyPercent(t *testing.T) {
	path, leaf := writeLazySession(t, 20, 64)
	view := &tui{width: 80, height: 24, model: "m"}
	defer view.resetTranscriptMemory()
	if !view.loadSessionFileHistory(path, leaf) {
		t.Fatal("loadSessionFileHistory returned false")
	}
	if view.historyLoader == nil {
		t.Fatal("expected older history")
	}
	before := len(view.items)
	view.scrollTotal = 100
	view.scrollMax = 100
	view.scroll = 79
	view.maybeLoadOlderHistory()
	if len(view.items) != before {
		t.Fatal("loaded older history before reaching 80%")
	}
	view.scroll = 80
	view.maybeLoadOlderHistory()
	if len(view.items) <= before {
		t.Fatal("did not load older history at 80%")
	}
}

func TestLazyHistoryProbe(t *testing.T) {
	const turns = 120
	path, leaf := writeLazySession(t, turns, 16*1024)

	var ms runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms)
	start := time.Now()
	old := &tui{width: 120, height: 36, model: "m"}
	h := newHistoryRestorer(old)
	fed := streamSessionFileHistory(path, leaf, h.feed)
	h.finish()
	oldElapsed := time.Since(start)
	runtime.GC()
	runtime.ReadMemStats(&ms)
	oldHeap := ms.HeapAlloc
	oldItems := len(old.items)
	old.resetTranscriptMemory()
	old = nil

	runtime.GC()
	runtime.ReadMemStats(&ms)
	start = time.Now()
	view := &tui{width: 120, height: 36, model: "m"}
	if !view.loadSessionFileHistory(path, leaf) {
		t.Fatal("lazy load failed")
	}
	newElapsed := time.Since(start)
	runtime.GC()
	runtime.ReadMemStats(&ms)
	newHeap := ms.HeapAlloc
	newItems := len(view.items)
	t.Logf("full-load: fed=%d items=%d elapsed=%s heap=%d", fed, oldItems, oldElapsed, oldHeap)
	t.Logf("lazy-initial: items=%d elapsed=%s heap=%d loader=%v", newItems, newElapsed, newHeap, view.historyLoader != nil)
	if newItems >= oldItems {
		t.Fatalf("lazy initial items=%d, full items=%d", newItems, oldItems)
	}
	for view.historyLoader != nil {
		view.loadOlderHistory()
	}
	if len(view.items) != oldItems {
		t.Fatalf("after loading all chunks items=%d, want %d", len(view.items), oldItems)
	}
	view.resetTranscriptMemory()
}
