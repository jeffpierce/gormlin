package onboardinglocal

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type observedOperationPush struct {
	scope  string
	status seam.LocalModelOperationStatus
}

type opSink struct {
	manager *Manager
	op      *operation
	events  chan observedOperationPush
}

func (o *opSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	if topic != seam.StateTopicLocalModels {
		return
	}
	o.manager.mu.Lock()
	status := o.op.view.Status
	o.manager.mu.Unlock()
	o.events <- observedOperationPush{scope: scope, status: status}
}

// A coalesced push must retain the operation's exact scope and make the final
// state observable; delivery is asynchronous and may merge intermediate work.
func TestOperationChangesArePushedWithTheirID(t *testing.T) {
	m := &Manager{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	lease, err := m.ensureStateDelivery().TryReserve("pull-1")
	if err != nil {
		t.Fatal(err)
	}
	op := &operation{id: "pull-1", stateScope: lease}
	sink := &opSink{manager: m, op: op, events: make(chan observedOperationPush, 8)}
	m.SetStateChangeSink(sink)
	t.Cleanup(func() {
		lease.Release()
		m.stateDelivery.FinishProducers()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if !m.stateDelivery.CloseWithin(ctx) {
			t.Error("state delivery did not finish")
		}
	})
	m.setStatus(op, "running", "")
	m.progress(op, "sha256:abc", 10, 100)
	m.fail(op, "provider_pull_failed")
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case event := <-sink.events:
			if event.scope != "pull-1" {
				t.Fatalf("push scope = %q, want pull-1", event.scope)
			}
			if event.status == seam.LocalModelFailed {
				return
			}
		case <-timer.C:
			t.Fatal("no exact-scope push observed the final failed state")
		}
	}
}
