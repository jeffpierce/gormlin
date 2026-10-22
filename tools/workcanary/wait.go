package main

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

func waitInvocation(ctx context.Context, l *ledger.Ledger, store *conversation.Store, producer *conversation.WorkProducer, origin seam.OpaqueID, auth *message.Authority, cancel bool, op seam.OpaqueID) (seam.WorkInvocation, seam.CancelOutcome, error) {
	deadline := time.NewTimer(90 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	cancelled := false
	var cancelOutcome seam.CancelOutcome
	for {
		inv, err := store.ReadWorkInvocation(ctx, producer, origin)
		if err != nil {
			return seam.WorkInvocation{}, cancelOutcome, err
		}
		if err == nil {
			turnStarted := false
			if cancel && inv.EffectStartedAt != nil {
				turnStarted, err = providerTurnStarted(ctx, l, op)
				if err != nil {
					return inv, cancelOutcome, err
				}
			}
			if cancel && !cancelled && (turnStarted || inv.TerminalAt != nil) {
				var cancelErr error
				cancelOutcome, cancelErr = auth.Cancel(ctx, op)
				if cancelErr != nil {
					return inv, cancelOutcome, cancelErr
				}
				cancelled = true
			}
			if inv.TerminalAt != nil {
				if cancel && !cancelled {
					var cancelErr error
					cancelOutcome, cancelErr = auth.Cancel(ctx, op)
					if cancelErr != nil {
						return inv, cancelOutcome, cancelErr
					}
				}
				return inv, cancelOutcome, nil
			}
		}
		select {
		case <-ctx.Done():
			return seam.WorkInvocation{}, cancelOutcome, ctx.Err()
		case <-deadline.C:
			return seam.WorkInvocation{}, cancelOutcome, errors.New("workcanary: bounded invocation wait expired")
		case <-tick.C:
		}
	}
}
