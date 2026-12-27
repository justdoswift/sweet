package main

import "os"

const (
	historyLazyInitialMessages = 30
	historyLazyChunkMessages   = 30
	historyLazyChunkBytes      = 2 << 20
	historyLazyTriggerPercent  = 80
)

// sessionHistoryLoader keeps only lightweight entry metadata and reads the
// active branch's message lines on demand. Segments end at user turns, so a
// tool call and its results stay in the same chunk.
type sessionHistoryLoader struct {
	f        *os.File
	entries  []sessionFileMeta
	segments [][]int
	nextSeg  int
	buf      []byte
}

func openSessionHistoryLoader(path, leafID string) *sessionHistoryLoader {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	entries, byID := scanSessionFile(f)
	chain := activeSessionChain(entries, byID, leafID)
	if len(chain) == 0 {
		_ = f.Close()
		return nil
	}
	l := &sessionHistoryLoader{f: f, entries: entries}
	l.buildSegments(chain)
	if len(l.segments) == 0 {
		_ = f.Close()
		return nil
	}
	return l
}

func (l *sessionHistoryLoader) close() {
	if l != nil && l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
}

func (l *sessionHistoryLoader) buildSegments(chain []int) {
	var cur []int
	for _, idx := range chain {
		e := l.entries[idx]
		if e.typ == "message" && e.role == "user" && len(cur) > 0 {
			l.segments = append(l.segments, cur)
			cur = nil
		}
		cur = append(cur, idx)
	}
	if len(cur) > 0 {
		l.segments = append(l.segments, cur)
	}
}

func (l *sessionHistoryLoader) segmentStats(seg []int) (int, int64) {
	msgs := 0
	var bytes int64
	for _, idx := range seg {
		e := l.entries[idx]
		if e.typ == "message" {
			msgs++
		}
		bytes += e.length
	}
	return msgs, bytes
}

func (l *sessionHistoryLoader) selectChunk(endSeg, targetMsgs int, targetBytes int64) int {
	if endSeg <= 0 {
		return 0
	}
	start := endSeg - 1
	msgs, bytes := l.segmentStats(l.segments[start])
	for start > 0 && msgs < targetMsgs && bytes < targetBytes {
		start--
		m, b := l.segmentStats(l.segments[start])
		msgs += m
		bytes += b
	}
	return start
}

func (l *sessionHistoryLoader) feedSegments(start, end int, h *historyRestorer) int {
	fed := 0
	for si := start; si < end; si++ {
		for _, idx := range l.segments[si] {
			e := l.entries[idx]
			if e.typ != "message" && e.typ != "compaction" {
				continue
			}
			msg, buf, ok := readSessionEntry(l.f, e, l.buf)
			l.buf = buf
			if !ok {
				continue
			}
			h.feed(msg)
			fed++
		}
	}
	return fed
}

func (t *tui) loadSessionFileHistory(path, leafID string) bool {
	if t.historyLoader != nil {
		t.historyLoader.close()
		t.historyLoader = nil
	}
	l := openSessionHistoryLoader(path, leafID)
	if l == nil {
		return false
	}
	start := l.selectChunk(len(l.segments), historyLazyInitialMessages, historyLazyChunkBytes)
	h := newHistoryRestorer(t)
	if l.feedSegments(start, len(l.segments), h) == 0 {
		l.close()
		return false
	}
	h.finish()
	l.nextSeg = start
	if start > 0 {
		t.historyLoader = l
	} else {
		l.close()
	}
	return true
}

func (t *tui) loadOlderHistory() bool {
	l := t.historyLoader
	if l == nil || l.nextSeg <= 0 {
		return false
	}
	start := l.selectChunk(l.nextSeg, historyLazyChunkMessages, historyLazyChunkBytes)
	oldItems := t.items
	t.items = nil
	h := newHistoryRestorer(t)
	h.quiet = true
	fed := l.feedSegments(start, l.nextSeg, h)
	if fed > 0 {
		h.finish()
	}
	older := t.items
	t.items = append(older, oldItems...)
	l.nextSeg = start
	if start == 0 {
		l.close()
		t.historyLoader = nil
	}
	// Prepending above the viewport must keep the same visible content: scroll
	// counts lines from the bottom, so leave it alone and let buildFrame
	// recompute the new total without applying its append-growth adjustment.
	t.scrollTotal = 0
	t.scrollMax = 0
	t.maybeSpillTranscript()
	return fed > 0
}

func (t *tui) maybeLoadOlderHistory() {
	if t.historyLoader == nil {
		return
	}
	if t.scrollMax <= 0 {
		if t.scrollTotal > 0 && t.scroll == 0 {
			t.loadOlderHistory()
		}
		return
	}
	if t.scroll <= 0 || t.scroll*100 < t.scrollMax*historyLazyTriggerPercent {
		return
	}
	t.loadOlderHistory()
}
