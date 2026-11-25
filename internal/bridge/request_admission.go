package bridge

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type requestAdmission struct {
	ctx       context.Context
	closeSafe bool
}

// The capability is captured from decoded purpose, never a lane/correlation ID.
// A request captured in an epoch a declined close (Stay) cancelled is rebound
// to the live epoch in beginRequest; only a close still in progress refuses it.
func (l *Lanes) captureRequest(env Envelope) Envelope {
	return l.captureRequestFrom(env, nil)
}

func (l *Lanes) requestEpoch() context.Context {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.jobCtx
}

func (l *Lanes) captureRequestFrom(env Envelope, epoch context.Context) Envelope {
	if env.admission != nil {
		return env
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	safe := closeSafeRequest(env)
	ctx := epoch
	if ctx == nil {
		ctx = l.jobCtx
	}
	if safe {
		ctx = l.lifetime
	}
	env.admission = &requestAdmission{ctx: ctx, closeSafe: safe}
	return env
}

func (l *Lanes) beginRequest(env Envelope) (Envelope, func(), bool) {
	env = l.captureRequest(env)
	l.mu.Lock()
	a := env.admission
	if l.closed || (l.closing && !a.closeSafe) {
		closed, closing := l.closed, l.closing
		l.mu.Unlock()
		l.log.Info("bridge: request refused, application closing", "module", string(seam.ModuleBridge),
			"correlation_id", env.CorrelationID, "schema", env.SchemaVersion, "closed", closed, "closing", closing)
		return env, func() {}, false
	}
	if a.ctx.Err() != nil {
		// Not closed and not closing, so the captured epoch was cancelled by a
		// close the person declined (Stay). The request is live in this epoch.
		live := l.jobCtx
		if a.closeSafe {
			live = l.lifetime
		}
		a = &requestAdmission{ctx: live, closeSafe: a.closeSafe}
		env.admission = a
		l.log.Info("bridge: request rebound to live epoch after declined close", "module", string(seam.ModuleBridge),
			"correlation_id", env.CorrelationID, "schema", env.SchemaVersion, "close_safe", a.closeSafe)
	}
	l.allIngress++
	if !a.closeSafe {
		l.ordinaryIngress++
	}
	l.mu.Unlock()
	var once sync.Once
	return env, func() {
		once.Do(func() {
			l.mu.Lock()
			l.allIngress--
			if !a.closeSafe {
				l.ordinaryIngress--
			}
			l.signalOrdinaryLocked()
			l.mu.Unlock()
		})
	}, true
}

// SubmitRequest admits a request under its lane's default key (defaultLaneKey):
// ordered per conversation or route on the command lane, at once on the control
// and diagnostic lanes. A route that knows its target calls SubmitKeyedRequest instead.
func (l *Lanes) SubmitRequest(which seam.AdmissionLane, env Envelope, job func(context.Context)) (bool, *seam.Rejection) {
	return l.SubmitKeyedRequest(which, defaultLaneKey(which, env), env, job)
}

// SubmitRecoveryRequest admits a request that runs at once on its own
// goroutine, whatever its lane: a control press or a longer round trip.
func (l *Lanes) SubmitRecoveryRequest(which seam.AdmissionLane, env Envelope, job func(context.Context)) (bool, *seam.Rejection) {
	return l.SubmitKeyedRequest(which, "", env, job)
}

func (env Envelope) guardJob(job func(context.Context)) func(context.Context) {
	return func(ctx context.Context) {
		if ctx.Err() != nil {
			if env.cancelCleanup != nil {
				env.cancelCleanup()
			}
			if env.cancelReply != nil {
				env.cancelReply()
			}
			return
		}
		job(ctx)
	}
}

// WaitOrdinary excludes close-safe response/observation jobs so beforeunload
// and retained cancellation answers cannot deadlock this producer boundary.
func (l *Lanes) WaitOrdinary(ctx context.Context) error {
	for {
		l.mu.Lock()
		if l.ordinaryChanged == nil {
			l.ordinaryChanged = make(chan struct{})
		}
		idle := l.ordinaryJobs == 0 && l.ordinaryIngress == 0
		changed := l.ordinaryChanged
		l.mu.Unlock()
		if idle {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
func (l *Lanes) signalOrdinaryLocked() {
	if l.ordinaryChanged != nil {
		close(l.ordinaryChanged)
	}
	l.ordinaryChanged = make(chan struct{})
}

// Permanent retirement also joins close-safe synchronous route entry. No new
// entry can be admitted once closed, even before a route submits its lane job.
func (l *Lanes) waitIngress() {
	for {
		l.mu.Lock()
		if l.ordinaryChanged == nil {
			l.ordinaryChanged = make(chan struct{})
		}
		idle, changed := l.allIngress == 0, l.ordinaryChanged
		l.mu.Unlock()
		if idle {
			return
		}
		<-changed
	}
}
