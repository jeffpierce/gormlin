package dagcontrol

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// gateWorkerContext blocks only in the actual process-wide worker. The
// scheduler-side context check remains nonblocking, as with a dependency that
// stops responding after the worker has taken its hint.
type gateWorkerContext struct {
	context.Context
	entered chan<- struct{}
	release <-chan struct{}
	active  *atomic.Int32
	peak    *atomic.Int32
}

func (g *gateWorkerContext) Err() error {
	pcs := make([]uintptr, 16)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		if strings.Contains(frame.Function, "/dagcontrol.cancelWorker") {
			active := g.active.Add(1)
			for peak := g.peak.Load(); active > peak && !g.peak.CompareAndSwap(peak, active); peak = g.peak.Load() {
			}
			g.entered <- struct{}{}
			<-g.release
			g.active.Add(-1)
			return context.Canceled
		}
		if !more {
			return nil
		}
	}
}

func TestCancelWorkerSaturationIsBoundedAndDrains(t *testing.T) {
	entered := make(chan struct{}, 2*cancelWorkerCount)
	release := make(chan struct{})
	var active, peak atomic.Int32
	services := make([]*Service, 2*cancelWorkerCount)
	for i := 0; i < cancelWorkerCount; i++ {
		services[i] = &Service{ctx: &gateWorkerContext{Context: context.Background(), entered: entered, release: release, active: &active, peak: &peak}}
		if err := services[i].scheduleCancelRecovery(); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < cancelWorkerCount; i++ {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("the bounded workers did not enter the barrier")
		}
	}
	for i := cancelWorkerCount; i < len(services); i++ {
		services[i] = &Service{ctx: &gateWorkerContext{Context: context.Background(), entered: entered, release: release, active: &active, peak: &peak}}
		if err := services[i].scheduleCancelRecovery(); err != nil {
			close(release)
			t.Fatalf("queue slot %d: %v", i, err)
		}
	}
	extra := &Service{ctx: context.Background()}
	if err := extra.scheduleCancelRecovery(); !errors.Is(err, errCancelWorkerCapacity) {
		close(release)
		t.Fatalf("full worker pool error = %v", err)
	}
	close(release)
	for i := cancelWorkerCount; i < len(services); i++ {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("queued hints did not drain after workers became available")
		}
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		pending := false
		for _, s := range services {
			pending = pending || s.cancelWorkers.Load() != 0
		}
		if !pending {
			break
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatal("a worker slot remained held after the barrier released")
		}
	}
	if got := peak.Load(); got != cancelWorkerCount {
		t.Fatalf("peak concurrent workers = %d, want %d", got, cancelWorkerCount)
	}
}
