package dagcontrol

import (
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// passBook records why the DAG loop was woken and the retries armed for a known time. The loop is blocked on
// its wake channel otherwise: nothing re-reads the runs on a clock.
type passBook struct {
	mu      sync.Mutex
	reasons map[string]int
	gen     uint64 // counts reported changes, so a sweep spanning pages knows one arrived during it
	release bool   // held runs are released on the next pass
	scan    retry  // the run scan failed
	cancel  retry  // a cancellation action is still unconfirmed; busy workers are not retried on a clock (cancel_workers.go)
	// rearm tells the loop to re-arm its timer without a pass: a cancellation worker armed a retry.
	rearm chan struct{}
}

func (b *passBook) rearmChan() chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rearm == nil {
		b.rearm = make(chan struct{}, 1)
	}
	return b.rearm
}

// retry is one backoff armed for a known time: one second doubling to a minute while its cause persists.
type retry struct {
	until time.Time
	delay time.Duration
}

func (r *retry) arm() {
	if !r.until.IsZero() && r.until.After(time.Now()) {
		return
	}
	r.delay = min(max(2*r.delay, time.Second), time.Minute)
	r.until = time.Now().Add(r.delay)
}

// signal records reason and wakes the loop with a non-blocking send, so a producer never waits on the service
// and many reports coalesce into one pass. change is true for a change reported by a producer.
func (s *Service) signal(reason string, change bool) {
	s.book.add(reason, change)
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// releaseAndSignal releases every held run on the next pass and wakes the loop.
func (s *Service) releaseAndSignal(reason string) {
	s.book.mu.Lock()
	s.book.release = true
	s.book.mu.Unlock()
	s.signal(reason, true)
}

func (b *passBook) add(reason string, change bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reasons == nil {
		b.reasons = map[string]int{}
	}
	if len(b.reasons) < 64 {
		b.reasons[reason]++
	}
	if change {
		b.gen++
	}
}

func (b *passBook) generation() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.gen
}

// take clears and returns why the loop was woken, and whether held runs are released.
func (b *passBook) take() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	parts := make([]string, 0, len(b.reasons))
	for reason, n := range b.reasons {
		if n > 1 {
			reason += "x" + strconv.Itoa(n)
		}
		parts = append(parts, reason)
	}
	sort.Strings(parts)
	clear(b.reasons)
	release := b.release
	b.release = false
	return strings.Join(parts, ","), release
}

func (b *passBook) armScanRetry()    { b.mu.Lock(); b.scan.arm(); b.mu.Unlock() }
func (b *passBook) disarmScanRetry() { b.mu.Lock(); b.scan = retry{}; b.mu.Unlock() }
func (b *passBook) disarmCancel()    { b.mu.Lock(); b.cancel = retry{}; b.mu.Unlock() }

// armCancelRetry is called from a cancellation worker, so it also tells the loop to re-arm its timer.
func (b *passBook) armCancelRetry() {
	b.mu.Lock()
	b.cancel.arm()
	b.mu.Unlock()
	select {
	case b.rearmChan() <- struct{}{}:
	default:
	}
}

func (b *passBook) nextRetry() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	at := b.scan.until
	if !b.cancel.until.IsZero() && (at.IsZero() || b.cancel.until.Before(at)) {
		at = b.cancel.until
	}
	return at
}

// fireDue stops the retries due at now (their delays are kept, so a repeated failure waits longer) and
// reports whether any was due.
func (b *passBook) fireDue(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	fired := false
	for _, r := range []*retry{&b.scan, &b.cancel} {
		if !r.until.IsZero() && !r.until.After(now) {
			r.until, fired = time.Time{}, true
		}
	}
	return fired
}

// loop is blocked until a change is reported or an armed retry is due. It runs one catch-up pass when the
// host is ready, since a change made while Gormlin was closed has no event.
func (s *Service) loop() {
	defer close(s.done)
	if s.cfg.Ready != nil {
		select {
		case <-s.ctx.Done():
			return
		case <-s.cfg.Ready:
		}
	}
	s.cfg.Logger.Info("DAG executor started", "receipt", true, "mode", "event-driven", "runs_per_scan", runsPerScan, "admissions_per_scan", admissionsPerScan,
		"wakes_on", "run created or controlled, hold begun or ruled or ended, run file written, child enrolled, admission decision, invocation, stop, child result captured, turn lifecycle frame, context rollover settled, conversation unarchived, first Main of an agent, configuration changed, armed retry due, dispatch stall or transient retry timer due",
		"catch_up", "one pass when the host is published")
	s.signal("catch_up", true)
	rearm := s.book.rearmChan()
	var burst burstGuard
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		var due <-chan time.Time
		if at := s.nextDue(); !at.IsZero() {
			timer.Reset(max(time.Until(at), 0))
			due = timer.C
		} else {
			timer.Stop()
		}
		select {
		case <-s.ctx.Done():
			s.cfg.Logger.Info("DAG executor stopped", "receipt", true)
			return
		case <-rearm:
			continue
		case <-s.wake:
		case now := <-due:
			s.firedThrough = now
			s.book.fireDue(now)
			s.book.add("retry_due", false)
		}
		reasons, release := s.book.take()
		if release {
			s.releaseHolds()
		}
		if wait, first := burst.admit(time.Now()); wait > 0 {
			if first {
				s.cfg.Logger.Warn("DAG executor is woken without pause", "passes_per_second", burstLimit, "woken_by", reasons,
					"effect", "passes wait out the rest of each second while a producer keeps reporting changes")
			}
			select {
			case <-s.ctx.Done():
				s.cfg.Logger.Info("DAG executor stopped", "receipt", true)
				return
			case <-time.After(wait):
			}
		}
		s.passes.Add(1)
		s.tick(reasons) // the pass's unit event carries woken_by and cursor
	}
}
