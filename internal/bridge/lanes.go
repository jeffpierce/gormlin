package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/depwait"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type laneJob struct {
	closeSafe  bool
	ctx        context.Context
	corr       string
	fn         func(context.Context)
	enqueuedAt time.Time
	recovery   bool
	module     seam.ModuleName
	schema     string
}

type activeLaneJob struct {
	lane     seam.AdmissionLane
	corr     string
	recovery bool
}

// lane is an unbounded FIFO. wake is a coalescing notification, not storage;
// queue and closed are read or changed only while Lanes.mu is held.
type lane struct {
	name  seam.AdmissionLane
	queue []laneJob
	wake  chan struct{}
}

// Lanes owns three independent FIFO drainers. A slow command cannot occupy
// the cancel or diagnostic drainer. closeDone represents settlement of every
// job accepted before Close, including jobs that observe the canceled context.
type Lanes struct {
	log *slog.Logger

	mu              sync.Mutex
	closed          bool
	closing         bool
	lifetime        context.Context
	lifetimeCancel  context.CancelFunc
	command         *lane
	cancel          *lane
	diagnostic      *lane
	jobCtx          context.Context
	jobCancel       context.CancelFunc
	closeDone       chan struct{}
	closeStarted    bool
	activeJobs      int
	pendingJobs     int
	ordinaryJobs    int
	ordinaryIngress int
	allIngress      int
	ordinaryChanged chan struct{}
	nextJobID       uint64
	active          map[uint64]activeLaneJob
	recoveryWg      sync.WaitGroup
	drainWg         sync.WaitGroup
	marks           map[string]laneMark
}

func NewLanes(log *slog.Logger) *Lanes {
	if log == nil {
		log = slog.Default()
	}
	lifetime, lifetimeCancel := context.WithCancel(context.Background())
	jobCtx, jobCancel := context.WithCancel(lifetime)
	l := &Lanes{
		log: log, jobCtx: jobCtx, jobCancel: jobCancel, closeDone: make(chan struct{}),
		lifetime: lifetime, lifetimeCancel: lifetimeCancel,
		active:     make(map[uint64]activeLaneJob),
		command:    &lane{name: seam.LaneCommand, wake: make(chan struct{}, 1)},
		cancel:     &lane{name: seam.LaneCancel, wake: make(chan struct{}, 1)},
		diagnostic: &lane{name: seam.LaneDiagnostic, wake: make(chan struct{}, 1)},
	}
	l.drainWg.Add(3)
	go l.drain(l.command)
	go l.drain(l.cancel)
	go l.drain(l.diagnostic)
	return l
}

func (l *Lanes) laneFor(which seam.AdmissionLane) *lane {
	switch which {
	case seam.LaneCommand:
		return l.command
	case seam.LaneCancel:
		return l.cancel
	case seam.LaneDiagnostic:
		return l.diagnostic
	default:
		return nil
	}
}

// Submit appends to the selected FIFO while holding only the short queue lock.
// It never waits for a lane job and never refuses for capacity.
func (l *Lanes) Submit(which seam.AdmissionLane, corr string, job func(context.Context)) (bool, *seam.Rejection) {
	return l.submit(which, corr, job, false)
}
func (l *Lanes) submit(which seam.AdmissionLane, corr string, job func(context.Context), closeSafe bool, captured ...context.Context) (bool, *seam.Rejection) {
	ln := l.laneFor(which)
	if ln == nil {
		return false, l.reject(which, corr, seam.RejectInvalidTarget, 0)
	}
	l.mu.Lock()
	if l.closed || (l.closing && !closeSafe) {
		depth := len(ln.queue)
		l.mu.Unlock()
		return false, l.reject(which, corr, seam.RejectShuttingDown, depth)
	}
	module := seam.ModuleBridge
	mark := l.admitMarkLocked(corr)
	if mark.poll {
		module = seam.ModulePoll
	}
	jobCtx := l.jobCtx
	if closeSafe {
		jobCtx = l.lifetime
	}
	if len(captured) != 0 {
		jobCtx = captured[0]
	}
	if jobCtx.Err() != nil {
		l.mu.Unlock()
		return false, l.reject(which, corr, seam.RejectShuttingDown, 0)
	}
	ln.queue = append(ln.queue, laneJob{ctx: jobCtx, closeSafe: closeSafe, corr: corr, fn: job, enqueuedAt: time.Now(), module: module, schema: mark.schema})
	if !closeSafe {
		l.ordinaryJobs++
	}
	l.pendingJobs++
	depth := len(ln.queue)
	notify(ln)
	l.mu.Unlock()
	l.log.Info("enqueue", seam.LogKeyModule, string(module),
		"lane", string(which), "correlation_id", corr, "depth", depth, "bound", 0)
	return true, nil
}

func (l *Lanes) reject(which seam.AdmissionLane, corr string, code seam.RejectionCode, depth int) *seam.Rejection {
	return &seam.Rejection{
		Envelope: seam.Envelope{TraceID: seam.OpaqueID(corr), CreatedAt: time.Now(), Redaction: seam.StandardRedaction()},
		Lane:     which, Code: code, Bound: 0, ObservedDepth: depth, Error: nil,
	}
}

func notify(ln *lane) {
	select {
	case ln.wake <- struct{}{}:
	default:
	}
}

func (l *Lanes) drain(ln *lane) {
	defer l.drainWg.Done()
	for {
		l.mu.Lock()
		if len(ln.queue) > 0 {
			j := ln.queue[0]
			ln.queue[0] = laneJob{}
			ln.queue = ln.queue[1:]
			l.mu.Unlock()
			l.log.Info("dequeue-start", seam.LogKeyModule, j.logModule(),
				"lane", string(ln.name), "correlation_id", j.corr,
				"queue_depth", l.depth(ln), "wait_ms", time.Since(j.enqueuedAt).Milliseconds())
			l.runJob(ln.name, j)
			continue
		}
		closed := l.closed
		l.mu.Unlock()
		if closed {
			return
		}
		<-ln.wake
	}
}

func (l *Lanes) depth(ln *lane) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(ln.queue)
}

func (l *Lanes) runJob(which seam.AdmissionLane, j laneJob) {
	jobID, startedAt := l.trackJob(which, j)
	defer func() {
		l.settleJob(jobID, which, j, startedAt)
	}()
	defer func() {
		if recovered := recover(); recovered != nil {
			l.log.Error("job panic recovered", seam.LogKeyModule, string(seam.ModuleBridge),
				"lane", string(which), "correlation_id", j.corr, "panic", recovered)
		}
	}()
	if j.fn == nil {
		return
	}
	jobCtx := j.ctx
	if jobCtx == nil {
		l.mu.Lock()
		jobCtx = l.jobCtx
		l.mu.Unlock()
	}
	if j.recovery {
		// Runs beside the drainers, so it holds nobody. A slow one still gets a
		// serve-time receipt: a Stop that took 3 s must be visible in the log.
		serveStart := time.Now()
		defer func() { l.reportRecoveryServe(which, j, serveStart) }()
		j.fn(jobCtx)
		return
	}
	// A drainer job holds every request queued behind it: its hold receipt
	// names what it waited on (lanes_hold.go).
	ctx, waits := depwait.With(jobCtx)
	watch := watchHold()
	defer func() { watch.stop(); l.reportHold(which, j, startedAt, waits, watch) }()
	j.fn(ctx)
}

// Depths returns a point-in-time queue observation. Bound zero means there is
// no configured queue ceiling; depth is the actual queued (not running) work.
func (l *Lanes) Depths() map[seam.AdmissionLane]seam.QueueDepth {
	l.mu.Lock()
	defer l.mu.Unlock()
	return map[seam.AdmissionLane]seam.QueueDepth{
		seam.LaneCommand:    {Lane: seam.LaneCommand, Bound: 0, Depth: len(l.command.queue)},
		seam.LaneCancel:     {Lane: seam.LaneCancel, Bound: 0, Depth: len(l.cancel.queue)},
		seam.LaneDiagnostic: {Lane: seam.LaneDiagnostic, Bound: 0, Depth: len(l.diagnostic.queue)},
	}
}

// Close stops new admission, cancels the lifetime context, and lets each
// drainer invoke every already-admitted callback with that canceled context so
// its owner can settle/reply. It waits for those callbacks or returns ctx's
// error; cooperative callbacks continue settling after a caller timeout.
func (l *Lanes) Close(ctx context.Context) error {
	l.Retire()
	l.mu.Lock()
	done := l.closeDone
	l.mu.Unlock()
	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		l.logUnsettledSnapshot(ctx.Err())
		return fmt.Errorf("bridge: lanes close still settling admitted work: %w", ctx.Err())
	}
}
