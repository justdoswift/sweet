package main

import (
	"time"
)

// frameInterval bounds how often streamed updates repaint the TUI. Streaming
// deltas arrive many times per second; rebuilding the frame on each one wastes
// CPU without a visible gain, so they are coalesced into one paint per frame.
// Interactive events (keys, prompts, tool start/end) still paint immediately.
const frameInterval = 33 * time.Millisecond

// framePace decides when the TUI should paint next. It is driven by the main
// loop's select: non-immediate updates schedule one timer for the next frame,
// and the timer's channel fires once it is due.
type framePace struct {
	interval time.Duration
	lastDraw time.Time
	pending  bool
	timer    *time.Timer
}

func newFramePace(interval time.Duration) *framePace {
	return &framePace{interval: interval}
}

// due is the timer channel to include in the main select, or nil when no
// delayed frame is pending.
func (p *framePace) due() <-chan time.Time {
	if p.timer == nil || !p.pending {
		return nil
	}
	return p.timer.C
}

// ready marks a fired timer's frame as drawn.
func (p *framePace) ready(now time.Time) bool {
	if !p.pending {
		return false
	}
	p.pending = false
	p.lastDraw = now
	return true
}

// shouldDraw reports whether a paintable change should render now. Immediate
// changes always render (and cancel any scheduled frame); streamed changes
// render at most once per interval, scheduling a trailing frame otherwise.
func (p *framePace) shouldDraw(now time.Time, immediate bool) bool {
	if immediate {
		p.cancel()
		p.lastDraw = now
		return true
	}
	if p.pending {
		return false
	}
	wait := p.interval - now.Sub(p.lastDraw)
	if wait <= 0 {
		p.lastDraw = now
		return true
	}
	p.pending = true
	if p.timer == nil {
		p.timer = time.NewTimer(wait)
	} else {
		p.stopTimer()
		p.timer.Reset(wait)
	}
	return false
}

func (p *framePace) stopTimer() {
	if p.timer == nil {
		return
	}
	if !p.timer.Stop() {
		select {
		case <-p.timer.C:
		default:
		}
	}
}

func (p *framePace) cancel() {
	if p.timer != nil {
		p.stopTimer()
	}
	p.pending = false
}

func (p *framePace) stop() {
	p.cancel()
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
}
