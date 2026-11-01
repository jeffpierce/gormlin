package codex

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const recoveryStopTimeout = 25 * time.Second

type recoveryResumeParams struct {
	ThreadID     string `json:"threadId"`
	ExcludeTurns bool   `json:"excludeTurns"`
}

type recoveryResumeResult struct {
	Thread struct {
		ID string `json:"id"`
	} `json:"thread"`
}

type recoveryTerminal struct {
	ThreadID string `json:"threadId"`
	Turn     struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"turn"`
}

// StopRetained reattaches only to the saved thread, and interrupts only the
// exact saved turn after the caller durably reserves that effect.
func (i *RecoveryInspector) StopRetained(
	ctx context.Context,
	attempt seam.SavedProviderAttempt,
	credential seam.CredentialHandle,
	allowInterrupt bool,
	beforeInterrupt func(context.Context) error,
) (out seam.ProviderStopResult) {
	out = seam.ProviderStopResult{}
	startedAt := time.Now()
	o := seam.RecoveryObservation{
		ThreadID: attempt.Session.ProviderSessionID,
		TurnID:   attempt.Session.ProviderTurnID,
		State:    "unavailable",
	}
	log := i.log
	if log == nil {
		log = slog.Default()
	}
	defer func() {
		var completedAt any
		if o.CompletedAt != nil {
			completedAt = *o.CompletedAt
		}
		log.Info("codex: recovery stop decision",
			"operation_id", attempt.OperationID,
			"thread_id", o.ThreadID,
			"turn_id", o.TurnID,
			"reason", out.Reason,
			"state", o.State,
			"reported_turn_status", o.ReportedTurnStatus,
			"completed_at", completedAt,
			"interrupt_acknowledged", out.InterruptAcknowledged,
			"terminal_notification", out.TerminalNotification,
			"elapsed_ms", time.Since(startedAt).Milliseconds(),
		)
	}()
	out.Observation = o
	if isCapturedProtocolCredential(credential) {
		out.Reason = capturedTransportRequired
		return out
	}
	source, sourceOK := credential.(seam.CredentialSource)
	proc, processOK := credential.(seam.ProcessCredentialHandle)
	if !sourceOK || !processOK || source.SourceIdentity() == "" ||
		source.SourceIdentity() != attempt.Decision.CredentialSource ||
		o.ThreadID == "" || o.TurnID == "" {
		out.Reason = "saved_profile_or_turn_unqualified"
		return out
	}
	o.CredentialSource = source.SourceIdentity()
	ctx, cancel := context.WithTimeout(ctx, recoveryStopTimeout)
	defer cancel()
	transport := i.factory()
	if transport == nil {
		out.Reason = "provider_transport_unavailable"
		return out
	}
	if err := transport.Dial(ctx, proc.Env()); err != nil {
		out.Reason = "provider_rejoin_failed"
		return out
	}
	defer transport.Close()
	out.Observation = o
	return stopConnected(ctx, i, transport, attempt, out, allowInterrupt, beforeInterrupt)
}

func waitRecoveryTerminal(ctx context.Context, transport Transport, expected seam.RecoveryObservation) (string, string) {
	releaseMessage := inboundMessageReleaseScope()
	defer releaseMessage(nil)
	for {
		select {
		case <-ctx.Done():
			return "", "terminal_notification_unconfirmed"
		case msg, open := <-transport.Notifications():
			if !open {
				return "", "terminal_notification_channel_closed"
			}
			releaseMessage(&msg)
			if msg.Method != notifyTurnCompleted || msg.Request || msg.ID != nil {
				continue
			}
			var event recoveryTerminal
			if json.Unmarshal(msg.Params, &event) != nil {
				return "", "terminal_notification_unqualified"
			}
			if event.ThreadID == "" || event.Turn.ID == "" {
				return "", "terminal_notification_unqualified"
			}
			if event.ThreadID != expected.ThreadID || event.Turn.ID != expected.TurnID {
				continue
			}
			if !isTerminalState(event.Turn.Status) {
				return "", "terminal_notification_status_unqualified"
			}
			return event.Turn.Status, ""
		}
	}
}

func isTerminalState(state string) bool {
	return state == "completed" || state == "interrupted" || state == "failed"
}

var _ seam.ProviderRecoveryStopper = (*RecoveryInspector)(nil)
