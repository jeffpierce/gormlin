package joboutput

import (
	"sync"
	"time"
)

// outputPushEvery bounds how often appended output tells the page to re-read the jobs topic. The job
// envelope is only rewritten every coverageRecordEvery, so without this a command that prints a burst and
// then goes quiet showed only the first chunk (SURVEY-P1 F-06). A push carries no data: it costs one read.
const outputPushEvery = 500 * time.Millisecond

// notifyOutputAppended reports that a job's command output grew. Var so tests can observe it.
var notifyOutputAppended = func(s *Store) {
	if s != nil && s.placement != nil {
		s.placement.SidecarChanged("command")
	}
}

var outputPushers sync.Map // *capture -> *outputPusher

// outputPusher is a leading + trailing throttle: the first append of a burst pushes at once, later appends
// inside the window schedule one push at the window's end, so the last chunk of a burst always pushes.
type outputPusher struct {
	mu    sync.Mutex
	last  time.Time
	timer *time.Timer
	done  bool
}

// outputAppended is called after an append has committed and every output lock is released.
func (c *capture) outputAppended() {
	v, _ := outputPushers.LoadOrStore(c, &outputPusher{})
	p := v.(*outputPusher)
	p.mu.Lock()
	if p.done || p.timer != nil {
		p.mu.Unlock() // finished, or a trailing push is already scheduled and will follow this append
		return
	}
	wait := outputPushEvery - time.Since(p.last)
	if wait <= 0 {
		p.last = time.Now()
		p.mu.Unlock()
		notifyOutputAppended(c.store)
		return
	}
	p.timer = time.AfterFunc(wait, func() {
		p.mu.Lock()
		p.timer = nil
		stop := p.done
		p.last = time.Now()
		p.mu.Unlock()
		if !stop {
			notifyOutputAppended(c.store)
		}
	})
	p.mu.Unlock()
}

// stopOutputPushes ends the capture's throttle; the final envelope write pushes on its own.
func (c *capture) stopOutputPushes() {
	if v, ok := outputPushers.LoadAndDelete(c); ok {
		p := v.(*outputPusher)
		p.mu.Lock()
		p.done = true
		if p.timer != nil {
			p.timer.Stop()
		}
		p.mu.Unlock()
	}
}
