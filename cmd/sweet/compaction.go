package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/justdoswift/sweet/sweet"
)

// compactRPCBudget bounds how long the TUI waits for the compact RPC. The
// runtime gives the summarization request up to 15 minutes for a very large
// history, so the client must not give up before that: a shorter timeout would
// report a failure for a compaction that actually succeeded, and the late
// response is already discarded by then.
const compactRPCBudget = 16 * time.Minute

// queuedPrompt is a message submitted while compaction was running. It keeps
// both the text and image attachments so it can be withdrawn back into the
// composer unchanged or sent as a normal prompt later.
type queuedPrompt struct {
	text   string
	shown  string
	images []sweet.Image
}

type compactionEndPayload struct {
	Reason       string `json:"reason"`
	Aborted      bool   `json:"aborted"`
	WillRetry    bool   `json:"willRetry"`
	ErrorMessage string `json:"errorMessage"`
	Result       *struct {
		Summary string `json:"summary"`
	} `json:"result"`
}

func (t *tui) startCompaction() {
	t.compacting = true
	t.compactionStarted = t.clockNow()
	t.compactionErr = ""
	t.compactionAborted = false
	t.compactionEventSeen = true
	if t.statusOverride == "正在中止" {
		t.statusOverride = ""
	}
	// Pre-compaction usage no longer describes the live context; wait for
	// the next assistant response to report the compacted size.
	t.contextTokens = 0
	t.contextKnown = false
}

// alreadyCompactedReason reports whether Pi rejected a compaction request only
// because the session branch already ends in a compaction entry. The context
// is already compacted, so this is a completed state rather than a failure.
func alreadyCompactedReason(reason string) bool {
	detail := strings.TrimSpace(reason)
	lower := strings.ToLower(detail)
	for _, prefix := range []string{"compaction failed: ", "compaction cancelled: "} {
		if strings.HasPrefix(lower, prefix) {
			detail = strings.TrimSpace(detail[len(prefix):])
			break
		}
	}
	return strings.EqualFold(detail, "already compacted")
}

// finishAlreadyCompacted closes a compaction request whose session is already
// compacted. Pending prompts were only paused behind a possible compaction
// failure, so let them proceed once the benign result is known.
func (t *tui) finishAlreadyCompacted() {
	t.compacting = false
	t.compactionStarted = time.Time{}
	t.contextTokens = 0
	t.contextKnown = false
	t.compactionErr = ""
	t.compactionAborted = false
	t.compactionEventSeen = true
	if t.statusOverride == "正在中止" {
		t.statusOverride = ""
	}
	t.drainQueued()
}

func (t *tui) finishCompaction(ev sweet.Record) {
	var p compactionEndPayload
	if len(ev.Raw) > 0 {
		_ = json.Unmarshal(ev.Raw, &p)
	}
	t.compactionEventSeen = true
	if p.Aborted || p.WillRetry || strings.TrimSpace(p.ErrorMessage) != "" {
		reason := strings.TrimSpace(p.ErrorMessage)
		if alreadyCompactedReason(reason) {
			t.finishAlreadyCompacted()
			return
		}
		if reason == "" {
			switch {
			case p.Aborted:
				reason = "cancelled"
			case p.WillRetry:
				reason = "将重试"
			default:
				reason = "未知错误"
			}
		}
		t.setCompactionFailure(reason, p.Aborted)
		return
	}
	t.compacting = false
	t.compactionStarted = time.Time{}
	t.contextTokens = 0
	t.contextKnown = false
	t.compactionErr = ""
	t.compactionAborted = false
	t.drainQueued()
}

// setCompactionFailure records a terminal compaction failure and keeps any
// pending prompts paused until a retry succeeds or they are withdrawn.
func (t *tui) setCompactionFailure(reason string, aborted bool) {
	t.compacting = false
	t.compactionStarted = time.Time{}
	t.contextTokens = 0
	t.contextKnown = false
	t.compactionErr = reason
	t.compactionAborted = aborted
	if t.statusOverride == "正在中止" {
		t.statusOverride = ""
	}
	lower := strings.ToLower(reason)
	detail := reason
	switch {
	case strings.HasPrefix(lower, "compaction failed: "):
		detail = reason[len("compaction failed: "):]
	case strings.HasPrefix(lower, "compaction cancelled: "):
		detail = reason[len("compaction cancelled: "):]
	}
	note := reason
	if aborted {
		if reason == "cancelled" {
			note = "压缩已取消"
		} else if !strings.HasPrefix(reason, "压缩") {
			note = "压缩已取消：" + detail
		}
	} else if !strings.HasPrefix(reason, "压缩") {
		note = "压缩失败：" + detail
	}
	t.items = append(t.items, item{kind: itemNote, text: note})
	if len(t.queued) > 0 {
		t.items = append(t.items, item{kind: itemNote, text: fmt.Sprintf("%d 条待发消息未发送；可重试 /compact，或在输入框为空时按 Esc 撤回最后一条。", len(t.queued))})
	}
}

func (t *tui) failCompactionRequest(reason string) {
	if !t.compacting || t.compactionEventSeen || t.compactionErr != "" {
		return
	}
	t.setCompactionFailure(reason, false)
}

func (t *tui) enqueuePrompt(text string, images []sweet.Image, shown string) {
	t.queued = append(t.queued, queuedPrompt{text: text, shown: shown, images: images})
	t.trace.note("user_queued", map[string]any{"text": text, "images": len(images), "queued": len(t.queued)})
}

// shouldAutoCompact checks the usage shown in the composer against the
// configured threshold. Unknown usage, an active turn, or a previous
// compaction failure never triggers another compaction behind the user's back.
func (t *tui) shouldAutoCompact() bool {
	if t.autoCompactPercent < 1 || t.autoCompactPercent > 99 || t.busy || t.compacting || t.compactionErr != "" || t.client == nil {
		return false
	}
	percent, ok := t.contextPercent()
	return ok && percent >= t.autoCompactPercent
}

// maybeAutoCompact starts automatic compaction when context usage has reached
// the configured threshold. It is used after a settled turn and after changing
// the threshold, as well as before sending a submitted prompt.
func (t *tui) maybeAutoCompact() bool {
	if !t.shouldAutoCompact() {
		return false
	}
	t.requestAutoCompaction()
	return true
}

// maybeAutoCompactAfterTurn runs after a settled agent turn. An aborted turn
// skips it so cancelling a request does not immediately start a background
// compaction.
func (t *tui) maybeAutoCompactAfterTurn(ev sweet.Record) bool {
	if len(ev.Raw) > 0 {
		var p struct {
			Aborted bool `json:"aborted"`
		}
		if json.Unmarshal(ev.Raw, &p) == nil && p.Aborted {
			return false
		}
	}
	return t.maybeAutoCompact()
}

// requestAutoCompaction starts compaction either for a submitted prompt
// already queued behind it or for a settled turn that reached the threshold.
// compaction_start/end drive the loading state and drainQueued sends any
// queued prompt only after a successful compaction.
func (t *tui) requestAutoCompaction() {
	if t.client == nil {
		return
	}
	percent, _ := t.contextPercent()
	t.compacting = true
	t.compactionStarted = t.clockNow()
	t.compactionErr = ""
	t.compactionAborted = false
	t.compactionEventSeen = false
	if t.statusOverride == "正在中止" {
		t.statusOverride = ""
	}
	t.contextTokens = 0
	t.contextKnown = false
	t.trace.note("auto_compact_request", map[string]any{"context_percent": percent, "threshold_percent": t.autoCompactPercent})
	t.addSlashNote(fmt.Sprintf("自动压缩：上下文 %d%%，阈值 %d%%", percent, t.autoCompactPercent))
	t.callSlash("compact", map[string]any{"type": "compact"}, compactRPCBudget, "auto")
}

// compactionStatusSpans replaces the context percentage on the composer's
// bottom border while compaction runs, and reports a terminal failure after.
// The live label is deliberately short so it survives narrow terminals; the
// elapsed time is a separate span and drops first.
func (t *tui) compactionStatusSpans() (sweet.Line, bool) {
	if t.compacting {
		elapsed := time.Duration(0)
		if !t.compactionStarted.IsZero() {
			elapsed = t.clockNow().Sub(t.compactionStarted)
			if elapsed < 0 {
				elapsed = 0
			}
		}
		return sweet.Line{
			{Text: "✻ 正在压缩", Style: "36"},
			{Text: " · ", Style: "2"},
			{Text: fmt.Sprintf("%d秒", int(elapsed/time.Second)), Style: "2"},
		}, true
	}
	if t.compactionErr != "" {
		if t.compactionAborted {
			return sweet.Line{{Text: "压缩已取消", Style: "33"}}, true
		}
		return sweet.Line{{Text: "压缩失败", Style: "31"}}, true
	}
	return nil, false
}

func (t *tui) shouldQueuePrompt() bool {
	if t.compacting {
		return true
	}
	// A failed compaction keeps queued messages paused so they are never sent
	// unexpectedly. New submissions join the same queue until it is withdrawn
	// or a retried compaction succeeds.
	return t.compactionErr != "" && len(t.queued) > 0 && !t.busy
}

func (t *tui) withdrawQueuedPrompt() bool {
	if len(t.queued) == 0 || len(t.input) > 0 || len(t.images) > 0 {
		return false
	}
	last := t.queued[len(t.queued)-1]
	t.queued = t.queued[:len(t.queued)-1]
	t.input = []rune(last.text)
	t.cursor = len(t.input)
	t.images = append([]sweet.Image(nil), last.images...)
	t.scroll = 0
	t.slashInputChanged()
	t.trace.note("user_queue_withdrawn", map[string]any{"text": last.text, "images": len(last.images)})
	return true
}

func (t *tui) drainQueued() {
	if t.compacting || t.busy || t.compactionErr != "" || len(t.queued) == 0 {
		return
	}
	next := t.queued[0]
	t.queued = t.queued[1:]
	t.sendSubmitted(next.text, next.images, next.shown)
}

func oneLinePreview(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func fitPreview(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if sweet.DisplayWidth(s) <= maxWidth {
		return s
	}
	return truncateDisplay(s, maxWidth)
}

// queuedPromptLines draws the pending queue inside the composer above the
// editable input. innerW is the usable width between the box sides.
func (t *tui) queuedPromptLines(innerW int) []sweet.Line {
	if len(t.queued) == 0 {
		return nil
	}
	if innerW < 1 {
		innerW = 1
	}
	n := len(t.queued)
	state := fmt.Sprintf("待发 %d 条", n)
	detail := "等待发送"
	switch {
	case t.compacting:
		detail = "压缩完成后发送"
	case t.compactionErr != "":
		detail = "等待重试压缩"
	}
	prefix := sweet.Line{{Text: "○ ", Style: "36"}}
	prefixW := spansWidth(prefix)
	line := append(sweet.Line{}, prefix...)
	full := state + " · " + detail
	avail := innerW - prefixW
	if avail < 1 {
		avail = 1
	}
	if sweet.DisplayWidth(full) <= avail {
		line = append(line, sweet.Span{Text: state, Style: "36"}, sweet.Span{Text: " · " + detail, Style: "2"})
		hint := "Esc 撤回"
		if pad := avail - sweet.DisplayWidth(full) - sweet.DisplayWidth(hint); pad >= 2 {
			line = append(line, sweet.Span{Text: strings.Repeat(" ", pad) + hint, Style: "2"})
		}
	} else {
		line = append(line, sweet.Span{Text: fitPreview(full, avail), Style: "2"})
	}
	lines := []sweet.Line{line}
	show := n
	if show > 2 {
		show = 2
	}
	for i := 0; i < show; i++ {
		preview := oneLinePreview(t.queued[i].shown)
		lines = append(lines, sweet.Line{
			{Text: "↳ ", Style: "2"},
			{Text: fitPreview(preview, innerW-2)},
		})
	}
	if n > show {
		more := fmt.Sprintf("  … 另有 %d 条待发", n-show)
		lines = append(lines, sweet.Line{{Text: fitPreview(more, innerW), Style: "2"}})
	}
	return lines
}
