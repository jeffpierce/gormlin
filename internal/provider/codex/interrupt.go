package codex

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// requestInterrupt sends one bounded request against the exact observed turn.
// Acknowledgement is not terminal proof; awaitTurn keeps the notification drain.
func (a *Adapter) requestInterrupt(log *slog.Logger, session *seam.ProviderSession) error {
	ctx, cancel := context.WithTimeout(context.Background(), interruptTimeout)
	defer cancel()
	_, err := a.transport.Do(ctx, methodTurnInterrupt, turnInterruptParams{
		ThreadID: session.ProviderSessionID, TurnID: session.ProviderTurnID,
	})
	result, cause, status := "acknowledged", "", ""
	if err != nil {
		result, cause = "rejected", "interrupt_request_failed"
		if typed, ok := managedTypedFailure(BoundedRPCError(err)); ok {
			cause, status = typed.UnderlyingCause.Type, typed.UnderlyingCause.ProviderStatus
		}
	}
	log.Info("codex: interrupt request observed", "receipt", true,
		"thread_id", session.ProviderSessionID, "turn_id", session.ProviderTurnID,
		"method", methodTurnInterrupt, "result", result, "cause_type", cause,
		"provider_status", status, "terminal_proven", false)
	return err
}
