package codex

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
)

// The stream may stop consuming before the transport queue is empty. Only the
// original usage observer can retain those facts; no stream is reopened.
func (t *managedTransport) retainUndeliveredUsage(message InboundMessage) {
	defer message.releasePayload()
	if message.Request || message.Method != notifyTokenUsage || t.lateUsage == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := t.lateUsage(ctx, managedprocess.Event{Method: message.Method, Params: message.Params})
	t.bridgeUsageErr = errors.Join(t.bridgeUsageErr, err)
	if err != nil {
		t.log.Error("managed Codex buffered usage failed", "module", "provider.codex.managed", "receipt", true, "cause_type", "buffered_usage_persistence_failed", "effect", "usage for this turn not recorded")
	}
}

func (t *managedTransport) drainAdapterUsage() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	select {
	case <-t.bridgeDone:
	case <-ctx.Done():
		return errors.New("managed adapter usage drain uncertain")
	}
	result := t.bridgeUsageErr
	for message := range t.events {
		if message.Request || message.Method != notifyTokenUsage || t.lateUsage == nil {
			message.releasePayload()
			continue
		}
		if ctx.Err() != nil {
			message.releasePayload()
			return errors.Join(result, errors.New("managed adapter usage drain timed out"))
		}
		err := t.lateUsage(ctx, managedprocess.Event{Method: message.Method, Params: message.Params})
		message.releasePayload()
		if err != nil {
			t.log.Error("managed Codex buffered usage failed", "module", "provider.codex.managed", "receipt", true, "cause_type", "buffered_usage_persistence_failed", "effect", "usage for this turn not recorded")
			result = errors.Join(result, err)
		}
	}
	return result
}
