package codex

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
	"time"
)

type RecoveryInspector struct {
	factory func() Transport
	log     *slog.Logger
}

// Each inspection owns an independent connection. It never calls a method
// that creates/resumes a thread, starts a turn, or interrupts somebody's work.
func NewRecoveryInspector(factory func() Transport, log *slog.Logger) *RecoveryInspector {
	if log == nil {
		log = slog.Default()
	}
	return &RecoveryInspector{factory: factory, log: log}
}

func (i *RecoveryInspector) Inspect(ctx context.Context, a seam.SavedProviderAttempt, credential seam.CredentialHandle) seam.RecoveryObservation {
	o := seam.RecoveryObservation{ThreadID: a.Session.ProviderSessionID, TurnID: a.Session.ProviderTurnID, State: "unavailable"}
	if isCapturedProtocolCredential(credential) {
		o.Reason = capturedTransportRequired
		return o
	}
	source, ok := credential.(seam.CredentialSource)
	if !ok || source.SourceIdentity() == "" || source.SourceIdentity() != a.Decision.CredentialSource {
		o.Reason = "profile_affinity_missing_or_changed"
		return o
	}
	o.CredentialSource = source.SourceIdentity()
	proc, ok := credential.(seam.ProcessCredentialHandle)
	if !ok || o.ThreadID == "" || o.TurnID == "" {
		o.Reason = "attempt_coordinates_incomplete"
		return o
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	transport := i.factory()
	if err := transport.Dial(ctx, proc.Env()); err != nil {
		o.Reason = "provider_inspection_unavailable"
		return o
	}
	defer transport.Close()
	return i.inspectConnected(ctx, transport, o)
}

func (i *RecoveryInspector) inspectConnected(ctx context.Context, transport Transport, o seam.RecoveryObservation) seam.RecoveryObservation {
	// Each read must earn its own qualification. Callers re-use the target for
	// before/after checks; a failed later read cannot retain an earlier verdict.
	home := o.NativeHome
	o = seam.RecoveryObservation{NativeHome: home, ThreadID: o.ThreadID, TurnID: o.TurnID, CredentialSource: o.CredentialSource, State: "unavailable"}
	raw, err := transport.Do(ctx, "thread/read", map[string]any{"threadId": o.ThreadID, "includeTurns": false})
	if err != nil {
		o.Reason = "thread_read_failed"
		return o
	}
	var thread threadReadResult
	if json.Unmarshal(raw, &thread) != nil || thread.Thread.ID != o.ThreadID {
		o.Reason = "thread_identity_unqualified"
		return o
	}
	adapter := New("recovery-inspection", transport, i.log)
	tip := adapter.inspectTip(ctx, raw, false)
	o.HistoryMode, o.ThreadStatus, o.TipTurnID = tip.HistoryMode, tip.ThreadStatus, tip.TurnID
	o.ReportedTurnStatus, o.CompletedAt = tip.TurnStatus, tip.TurnCompletedAt
	if !tip.Complete || tip.Failure != "" {
		o.Reason = tip.Failure
		if tip.Failure == "latest_turn_missing" {
			o.State = "missing"
		}
		return o
	}
	if tip.TurnID == "" {
		o.State, o.Reason = "missing", "attempt_turn_missing"
		return o
	}
	if tip.TurnID != o.TurnID {
		o.Reason = "remote_tip_changed"
		return o
	}
	switch tip.TurnStatus {
	case "completed", "interrupted", "failed":
		// A fresh app-server synthesizes interrupted for an unfinished turn
		// owned elsewhere. Only explicit stable completion metadata qualifies
		// terminal evidence; absent metadata proves neither active nor terminal.
		if tip.TurnCompletedAt == nil || *tip.TurnCompletedAt <= 0 {
			o.Reason = "terminal_evidence_missing"
			return o
		}
		o.State = tip.TurnStatus
	case "inProgress":
		o.State = "active"
	default:
		o.Reason = "remote_turn_status_unqualified"
		return o
	}
	o.Qualified, o.Reason = true, "exact_attempt_tip_observed"
	return o
}
