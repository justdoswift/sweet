package main

import (
	"os"
	"sort"
	"strconv"

	"github.com/justdoswift/sweet/sweet"
)

// transcriptSpillBudget is how many bytes of message text stay in memory
// before older finalized messages are moved to a temporary spill file. The
// file is unlinked as soon as it is created, so it lives only as an open
// descriptor and never leaves a trace after Sweet exits or crashes.
var transcriptSpillBudget = 4 << 20

// transcriptLineCacheBudget caps the rendered-line caches kept for off-screen
// items. Visible items always keep their rendered lines; other recent items
// are kept until this approximate size budget is exceeded, so scrolling back
// stays fast without growing without bound.
var transcriptLineCacheBudget = 8 << 20

const transcriptSpillMinItem = 512

// lineCacheBytes approximates the memory held by a rendered line slice.
func lineCacheBytes(lines []sweet.Line) int {
	total := len(lines) * 24
	for _, line := range lines {
		total += len(line) * 24
		for _, sp := range line {
			total += len(sp.Text) + len(sp.Style)
		}
	}
	return total
}

func (it *item) rememberLines(lines []sweet.Line) {
	it.lines = lines
	it.cacheBytes = lineCacheBytes(lines)
}

func (it *item) dropLineCache() {
	it.lines = nil
	it.cacheW = 0
	it.cacheFor = ""
	it.cacheBytes = 0
	it.mdCache = sweet.MarkdownCache{}
}

// evictLineCache drops the oldest off-screen rendered-line caches until the
// approximate retained size fits the line cache budget. Items visible in the
// current frame (keepFrame == seq) and the actively streaming item are kept.
func (t *tui) evictLineCache(seq uint64) {
	type candidate struct {
		idx int
		seq uint64
	}
	var cands []candidate
	total := 0
	for i := range t.items {
		it := &t.items[i]
		if it.lines == nil {
			continue
		}
		if it.cacheBytes == 0 {
			it.cacheBytes = lineCacheBytes(it.lines)
		}
		total += it.cacheBytes
		if it.textBuf != nil {
			continue
		}
		if it.keepFrame != seq {
			cands = append(cands, candidate{i, it.keepFrame})
		}
	}
	if total <= transcriptLineCacheBudget {
		return
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].seq < cands[j].seq })
	for _, c := range cands {
		if total <= transcriptLineCacheBudget {
			break
		}
		it := &t.items[c.idx]
		total -= it.cacheBytes
		it.dropLineCache()
	}
}

// textKey identifies the content rendered for cache comparisons. In-memory
// items use the text itself (sharing its bytes), while spilled items use a
// small key so the old text can be garbage collected.
func (it *item) textKey() string {
	switch it.kind {
	case itemThinking:
		return "thinking:" + formatCount(it.thinkingTokens)
	case itemToolGroup:
		return "tools"
	}
	if it.spilled {
		return "spill:" + strconv.FormatInt(it.spillOff, 10) + ":" + strconv.Itoa(it.spillLen)
	}
	return it.text
}

func (t *tui) ensureSpillFile() *os.File {
	if t.spillFile != nil {
		return t.spillFile
	}
	f, err := os.CreateTemp("", "sweet-transcript-*")
	if err != nil {
		return nil
	}
	_ = os.Remove(f.Name())
	t.spillFile = f
	t.spillNext = 0
	return f
}

// itemText returns the item's full text, reading it back from the spill file
// when it is no longer kept in memory.
func (t *tui) itemText(it *item) string {
	if !it.spilled {
		return it.text
	}
	if it.spillLen <= 0 || t.spillFile == nil {
		return ""
	}
	buf := make([]byte, it.spillLen)
	n, err := t.spillFile.ReadAt(buf, it.spillOff)
	if err != nil && n <= 0 {
		return ""
	}
	return string(buf[:n])
}

// maybeSpillTranscript keeps the retained transcript text under the memory
// budget by moving the oldest non-streaming messages into the spill file.
func (t *tui) maybeSpillTranscript() {
	if transcriptSpillBudget <= 0 {
		return
	}
	total := 0
	for i := range t.items {
		if t.items[i].kind == itemToolGroup {
			continue
		}
		total += len(t.items[i].text)
	}
	if total <= transcriptSpillBudget {
		return
	}
	target := transcriptSpillBudget * 3 / 4
	for i := range t.items {
		if total <= target {
			break
		}
		it := &t.items[i]
		if it.spilled || len(it.text) < transcriptSpillMinItem {
			continue
		}
		if it.textBuf != nil {
			continue
		}
		f := t.ensureSpillFile()
		if f == nil {
			return
		}
		text := it.text
		off := t.spillNext
		n, err := f.WriteAt([]byte(text), off)
		if err != nil || n != len(text) {
			return
		}
		t.spillNext += int64(n)
		oldKey := it.hKey
		it.spilled = true
		it.spillOff = off
		it.spillLen = n
		it.text = ""
		it.lines = nil
		it.cacheW = 0
		it.cacheFor = ""
		it.cacheBytes = 0
		// The height cache still describes the same content; swap its text
		// key for the small spill key so the old text bytes are released.
		if it.hDone && oldKey == text {
			it.hKey = it.textKey()
		} else if oldKey == text {
			it.hKey = ""
		}
		total -= n
	}
}

// itemHeight returns the rendered line count of an item, caching it for
// off-screen text items so they do not need rendered lines kept in memory.
func (t *tui) itemHeight(it *item, idx, width int, expand bool) int {
	if it.kind == itemToolGroup {
		return len(it.renderWithText(width, expand, "", "tools", false))
	}
	key := it.textKey()
	if it.hDone && it.hW == width && it.hKey == key {
		return it.hLines
	}
	text := t.itemText(it)
	// Keep the fresh render for items that were visible in the previous
	// frame; the visible fill below would otherwise render them a second
	// time after a width change.
	keep := it.textBuf != nil || (t.frameSeq > 0 && it.keepFrame == t.frameSeq)
	lines := it.renderWithText(width, expand, text, key, keep)
	n := len(lines)
	it.hDone = true
	it.hLines = n
	it.hW = width
	it.hKey = key
	return n
}

// itemVisibleLines returns the rendered lines for an item on screen, keeping
// its rendered cache only for items that remain visible.
func (t *tui) itemVisibleLines(it *item, idx, width int, expand bool) []sweet.Line {
	if it.kind == itemToolGroup {
		return it.renderWithText(width, expand, "", "tools", false)
	}
	key := it.textKey()
	text := t.itemText(it)
	return it.renderWithText(width, expand, text, key, true)
}

func (t *tui) resetTranscriptMemory() {
	if t.historyLoader != nil {
		t.historyLoader.close()
		t.historyLoader = nil
	}
	if t.spillFile != nil {
		_ = t.spillFile.Close()
		t.spillFile = nil
	}
	t.spillNext = 0
	t.frameLayout = nil
	t.frameSeq = 0
}
