package dagcontrol_test

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// heldUsage is the product's usage store. While it is closed, a request waits
// in its admission, the last step before it leaves, as one does that waits for
// a spending limit.
type heldUsage struct {
	*usage.Store
	mu      sync.Mutex
	gate    chan struct{}
	waiting map[seam.OpaqueID]seam.OpaqueID // conversation -> the operation that waits here
}

func (h *heldUsage) BeginAttempt(ctx context.Context, attempt seam.UsageAttribution) error {
	h.mu.Lock()
	gate := h.gate
	if gate != nil {
		h.waiting[attempt.ConversationID] = attempt.OperationID
	}
	h.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return h.Store.BeginAttempt(ctx, attempt)
}

func (h *heldUsage) close() {
	h.mu.Lock()
	h.gate = make(chan struct{})
	h.mu.Unlock()
}

func (h *heldUsage) open() {
	h.mu.Lock()
	close(h.gate)
	h.gate = nil
	h.mu.Unlock()
}

// holds is the operation of a conversation that waits here.
func (h *heldUsage) holds(conversation seam.OpaqueID) seam.OpaqueID {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.waiting[conversation]
}

// leaves marks the request as sent, as an adapter does right before it sends it.
func leaves(ctx context.Context, observer seam.UsageObserver) error {
	if err := observer.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		return err
	}
	return observer.(seam.UsageDispatchObserver).DispatchStarted(ctx, time.Now().UTC())
}

func saidBefore(history seam.Transcript) string {
	var out strings.Builder
	say := func(content seam.Content) {
		for _, b := range content.Blocks {
			out.WriteString(b.Text)
		}
	}
	for _, entry := range history.Entries {
		if entry.WorkingTurns == nil {
			say(entry.Input)
			continue
		}
		for _, turn := range entry.WorkingTurns.Turns {
			if turn.Role == seam.WorkingTurnUser {
				say(turn.Content)
			}
		}
	}
	return out.String()
}
