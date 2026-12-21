package main

import (
	"strings"
	"testing"
	"time"
)

func TestFramePaceCoalescesStreamedUpdates(t *testing.T) {
	p := newFramePace(33 * time.Millisecond)
	defer p.stop()
	t0 := time.Now()
	if !p.shouldDraw(t0, false) {
		t.Fatal("first streamed update should paint immediately")
	}
	if p.shouldDraw(t0.Add(5*time.Millisecond), false) {
		t.Fatal("streamed update inside the frame interval should wait")
	}
	if p.due() == nil {
		t.Fatal("pending frame should expose its timer channel")
	}
	if p.shouldDraw(t0.Add(10*time.Millisecond), false) {
		t.Fatal("second streamed update inside the interval should still wait")
	}
	if !p.ready(t0.Add(33 * time.Millisecond)) {
		t.Fatal("due frame should be ready to paint")
	}
	if p.due() != nil {
		t.Fatal("timer channel should be cleared once the frame painted")
	}
}

func TestFramePaceImmediateCancelsPending(t *testing.T) {
	p := newFramePace(33 * time.Millisecond)
	defer p.stop()
	t0 := time.Now()
	if !p.shouldDraw(t0, false) {
		t.Fatal("first update should paint")
	}
	if p.shouldDraw(t0.Add(5*time.Millisecond), false) {
		t.Fatal("streamed update inside interval should wait")
	}
	if !p.shouldDraw(t0.Add(8*time.Millisecond), true) {
		t.Fatal("interactive event should paint immediately")
	}
	if p.pending || p.due() != nil {
		t.Fatal("immediate paint should cancel the pending frame")
	}
}

func TestFramePaceBurstCutsRedraws(t *testing.T) {
	p := newFramePace(33 * time.Millisecond)
	defer p.stop()
	t0 := time.Now()
	// 200 streamed deltas every 8ms: an unpaced loop paints 200 frames.
	const deltas = 200
	interval := 8 * time.Millisecond
	draws := 0
	var nextDue time.Time
	for i := 0; i < deltas; i++ {
		now := t0.Add(time.Duration(i) * interval)
		if !nextDue.IsZero() && !now.Before(nextDue) {
			if p.ready(now) {
				draws++
			}
			nextDue = time.Time{}
		}
		if p.shouldDraw(now, false) {
			draws++
		}
		if p.pending && nextDue.IsZero() {
			nextDue = p.lastDraw.Add(p.interval)
		}
	}
	if draws >= deltas/2 {
		t.Fatalf("paced burst painted %d of %d deltas, want at least 2x fewer frames", draws, deltas)
	}
	if draws == 0 {
		t.Fatal("paced burst painted nothing")
	}
	if got := p.interval; got != 33*time.Millisecond {
		t.Fatalf("frame interval = %v", got)
	}
}

func TestItemRenderCachesAndInvalidates(t *testing.T) {
	it := item{kind: itemUser, text: "hello 世界"}
	l1 := it.render(80, false)
	l2 := it.render(80, false)
	if len(l1) == 0 || len(l2) == 0 || &l1[0] != &l2[0] {
		t.Fatal("unchanged user item should reuse its cached lines")
	}
	if it.cacheW != 80 || it.cacheFor != "hello 世界" {
		t.Fatalf("user cache metadata = (%d, %q)", it.cacheW, it.cacheFor)
	}
	it.text = "changed text"
	l3 := it.render(80, false)
	joined := ""
	for _, l := range l3 {
		for _, s := range l {
			joined += s.Text
		}
	}
	if !strings.Contains(joined, "changed text") {
		t.Fatalf("changed user text not re-rendered: %q", joined)
	}
	it.render(40, false)
	if it.cacheW != 40 {
		t.Fatalf("width change should refresh the cache, cacheW=%d", it.cacheW)
	}

	note := item{kind: itemNote, text: "note one"}
	n1 := note.render(80, false)
	n2 := note.render(80, false)
	if &n1[0] != &n2[0] {
		t.Fatal("unchanged note should reuse its cached lines")
	}
	th := item{kind: itemThinking, thinkingTokens: 120}
	h1 := th.render(80, false)
	h2 := th.render(80, false)
	if &h1[0] != &h2[0] {
		t.Fatal("unchanged thinking line should reuse its cached lines")
	}
	th.thinkingTokens = 240
	h3 := th.render(80, false)
	if &h1[0] == &h3[0] {
		t.Fatal("thinking token change should re-render the line")
	}
}
