package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// badgeGap is the least time between two badge reads that changes started:
// usage moves with every recorded request, so a burst is read once.
var badgeGap = 2 * time.Second

// TaskbarBadgeDelivery writes the current waiting state to the native badge.
// It reads the badge once at start and again only when the alert view or a
// ceiling's inputs change (CeilingsChanged), a ceiling period starts or ends,
// the native sink becomes ready, the taskbar is recreated (Reapply), or a
// failed write is retried. Only one read and native update is in flight.
type TaskbarBadgeDelivery struct {
	authority seam.AlertsAuthority
	sender    TaskbarBadgeSender
	log       *slog.Logger
	wake      *statewatch.Signal
	force     atomic.Bool
	mu        sync.Mutex
	cancel    context.CancelFunc
	done      chan struct{}
	started   bool
	closed    bool
	closeOnce sync.Once
}

// badgeReader is the authority's badge-only read (Authority.ReadBadge).
type badgeReader interface {
	ReadBadge(context.Context) (seam.AlertBadgeObservation, time.Time, error)
}

type badgeSubscriber interface{ Subscribe() *statewatch.Signal }

// badgeSinkReady is an optional sender verb: closed once the native sink has
// finished starting, whether or not it became available.
type badgeSinkReady interface{ Ready() <-chan struct{} }

func NewTaskbarBadgeDelivery(authority seam.AlertsAuthority, sender TaskbarBadgeSender, log *slog.Logger) *TaskbarBadgeDelivery {
	if log == nil {
		log = slog.Default()
	}
	return &TaskbarBadgeDelivery{authority: authority, sender: sender, log: log, wake: statewatch.NewSignal(), done: make(chan struct{})}
}

// CeilingsChanged reports that usage or the ceiling rules moved, which can
// change whether a ceiling stopped dispatch.
func (d *TaskbarBadgeDelivery) CeilingsChanged() {
	if d != nil {
		d.wake.Raise()
	}
}

// Reapply writes the badge again even when it has not changed: the taskbar
// was recreated (Explorer restarted) and dropped its overlay.
func (d *TaskbarBadgeDelivery) Reapply() {
	if d != nil {
		d.force.Store(true)
		d.wake.Raise()
	}
}

func (d *TaskbarBadgeDelivery) Start(ctx context.Context) error {
	if d == nil {
		return fmt.Errorf("alerts: taskbar badge delivery unavailable")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return fmt.Errorf("alerts: taskbar badge delivery closed")
	}
	if d.started {
		return nil
	}
	if d.authority == nil || d.sender == nil {
		return fmt.Errorf("alerts: native taskbar badge sink unavailable")
	}
	// A host without any badge sink says so once at start.
	if !sinkSupported(d.sender) {
		return fmt.Errorf("alerts: native badge sink unavailable: %s", sinkReason(d.sender))
	}
	lifetime, cancel := context.WithCancel(ctx)
	d.cancel, d.started = cancel, true
	go d.loop(lifetime)
	return nil
}

func (d *TaskbarBadgeDelivery) Close() {
	if d == nil {
		return
	}
	d.closeOnce.Do(func() {
		d.mu.Lock()
		d.closed = true
		started, cancel := d.started, d.cancel
		d.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if started {
			<-d.done
		}
		if d.sender != nil {
			d.sender.Close()
		}
	})
}

func (d *TaskbarBadgeDelivery) loop(ctx context.Context) {
	defer close(d.done)
	if sub, ok := d.authority.(badgeSubscriber); ok {
		changes := sub.Subscribe()
		defer changes.Close()
		statewatch.Relay(ctx.Done(), changes.C(), d.wake)
	}
	if ready, ok := d.sender.(badgeSinkReady); ok {
		go func() {
			select {
			case <-ready.Ready():
				d.Reapply()
			case <-ctx.Done():
			}
		}()
	}
	d.log.Info("taskbar badge delivery started", "module", "alerts", "receipt", true, "sink", badgeSinkName,
		"wakes_on", "alert view change, usage or ceiling rule change, a ceiling period boundary, native sink ready, taskbar recreated, a failed write's retry")
	w := &badgeWriter{d: d, retry: statewatch.Backoff{First: 2 * time.Second, Max: time.Minute}}
	statewatch.Loop{Wake: d.wake.C(), Gap: badgeGap, Pass: func(now time.Time) time.Time { return w.pass(ctx, now) }}.Run(ctx)
}
