package alerts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TaskbarBadgeDelivery samples current host state rather than counting retained
// notifications. Periodic reapplication also restores overlays after Explorer
// recreates the taskbar. Only one sample and native update can be in flight.
type TaskbarBadgeDelivery struct {
	authority seam.AlertsAuthority
	sender    TaskbarBadgeSender
	log       *slog.Logger
	mu        sync.Mutex
	cancel    context.CancelFunc
	done      chan struct{}
	started   bool
	closed    bool
	closeOnce sync.Once
}

func NewTaskbarBadgeDelivery(authority seam.AlertsAuthority, sender TaskbarBadgeSender, log *slog.Logger) *TaskbarBadgeDelivery {
	if log == nil {
		log = slog.Default()
	}
	return &TaskbarBadgeDelivery{authority: authority, sender: sender, log: log, done: make(chan struct{})}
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
	// A host without any badge sink says so once at start instead of a
	// polling loop that fails every tick.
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
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var previous, previousFailure string
	for {
		if ctx.Err() != nil {
			return
		}
		readCtx, cancelRead := context.WithTimeout(ctx, 5*time.Second)
		view, err := d.authority.Read(readCtx)
		cancelRead()
		badge := view.Badge
		if err != nil {
			badge = seam.AlertBadgeObservation{Observed: false, Reason: "Current alert state is unavailable."}
		}
		if ctx.Err() != nil {
			return
		}
		writeCtx, cancelWrite := context.WithTimeout(ctx, 3*time.Second)
		writeErr := d.sender.Set(writeCtx, badge)
		cancelWrite()
		// The failure text is the cause alone; which step failed is its own field.
		failure, stage := "", ""
		switch {
		case err != nil:
			failure, stage = err.Error(), "read"
		case writeErr != nil:
			failure, stage = writeErr.Error(), "write"
		}
		signature := fmt.Sprintf("%t/%d/%t", badge.Observed, badge.WaitingCount, badge.CeilingStopped)
		absent := err == nil && errors.Is(writeErr, errBadgeServiceAbsent)
		if absent && failure != previousFailure {
			d.log.Info("taskbar badge not shown", "module", "alerts", "receipt", true, "sink", badgeSinkName,
				"decision", "skipped", "cause", failure, "effect", "this desktop shows no badge; the Alerts page says so")
		} else if failure != "" && failure != previousFailure {
			d.log.Warn("taskbar badge update failed", "module", "alerts", "sink", badgeSinkName, "stage", stage, "effect", "the taskbar badge is stale until the next successful update", "error", failure)
		} else if failure == "" && (signature != previous || previousFailure != "") {
			// sink_available=false: written, but the OS settings hide it (the
			// sink's Reason, on the Alerts surface, says which).
			d.log.Info("taskbar badge applied", "module", "alerts", "receipt", true, "sink", badgeSinkName,
				"observed", badge.Observed, "waiting_count", badge.WaitingCount, "ceiling_stopped", badge.CeilingStopped,
				"sink_available", d.sender.Available())
		}
		previous, previousFailure = signature, failure
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
