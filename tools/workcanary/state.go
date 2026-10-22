package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type savedDispatch struct {
	QueueObservation      *homeWaitReceipt           `json:"queue_observation,omitempty"`
	ActiveSiblingAtCancel seam.OpaqueID              `json:"active_sibling_at_cancel,omitempty"`
	NoEffectQualified     bool                       `json:"no_effect_qualified,omitempty"`
	InvocationID          seam.OpaqueID              `json:"invocation_id"`
	CredentialReferenceID seam.CredentialReferenceID `json:"credential_reference_id"`
	CredentialGeneration  int64                      `json:"credential_generation"`
	RouteGeneration       int                        `json:"route_generation"`
	ProviderSession       seam.ProviderSession       `json:"provider_session"`
	Kind                  string                     `json:"kind"`
	OriginID              seam.OpaqueID              `json:"origin_id"`
	AdmissionReceipt      seam.OpaqueID              `json:"admission_receipt_id"`
	OperationID           seam.OpaqueID              `json:"operation_id"`
	AcceptanceReceipt     seam.OpaqueID              `json:"acceptance_receipt_id"`
	TerminalState         string                     `json:"terminal_state,omitempty"`
	TerminalOutcome       seam.Outcome               `json:"terminal_outcome,omitempty"`
	Command               seam.WorkDispatchCommand   `json:"command"`
	QueuedCancellation    bool                       `json:"queued_cancellation,omitempty"`
	ProviderAttemptCount  int                        `json:"provider_attempt_count"`
	UsageAttemptCount     int                        `json:"usage_attempt_count"`
}
type decisionReceipt struct {
	DecisionID            seam.OpaqueID            `json:"decision_id"`
	ReceiptID             seam.OpaqueID            `json:"receipt_id"`
	OriginID              seam.OpaqueID            `json:"work_origin_id"`
	Command               seam.WorkDispatchCommand `json:"command"`
	RequestDigest         string                   `json:"request_digest"`
	Outcome               seam.Outcome             `json:"outcome"`
	RefusalCode           seam.Code                `json:"refusal_code,omitempty"`
	RefusalCause          string                   `json:"refusal_cause,omitempty"`
	ExactReplay           bool                     `json:"exact_replay,omitempty"`
	ChangedReplayConflict bool                     `json:"changed_replay_conflict,omitempty"`
	SinkFailureRetained   bool                     `json:"sink_failure_retained,omitempty"`
	PostPositiveReplay    bool                     `json:"post_positive_replay,omitempty"`
	PositiveCommandID     seam.OpaqueID            `json:"positive_command_id,omitempty"`
	PositiveOperationID   seam.OpaqueID            `json:"positive_operation_id,omitempty"`
	PositiveReceiptID     seam.OpaqueID            `json:"positive_receipt_id,omitempty"`
	CountsAfterRefusal    *durableCounts           `json:"counts_after_refusal,omitempty"`
	CountsBefore          *durableCounts           `json:"counts_before,omitempty"`
	CountsAfter           *durableCounts           `json:"counts_after,omitempty"`
}

type savedState struct {
	Schema               string                      `json:"schema"`
	LedgerIdentity       string                      `json:"ledger_identity"`
	Parent               seam.ConversationMutation   `json:"parent"`
	Producer             seam.WorkProducerIdentity   `json:"producer"`
	ProducerRevision     int64                       `json:"producer_revision"`
	Binding              seam.WorkBindingIntent      `json:"binding"`
	BindingCoordinate    seam.BindingCoordinate      `json:"binding_coordinate"`
	ConfigRevision       uint64                      `json:"config_revision"`
	Dispatches           []savedDispatch             `json:"dispatches"`
	Decision             *seam.WorkAdmissionDecision `json:"decision,omitempty"`
	DecisionPositive     *savedDispatch              `json:"decision_positive,omitempty"`
	DecisionSinkFailure  bool                        `json:"decision_sink_failure"`
	DecisionPostPositive bool                        `json:"decision_post_positive"`
	ChildResults         *savedChildResults          `json:"child_results,omitempty"`
	ChildRecovery        *savedChildRecovery         `json:"child_recovery,omitempty"`
}

type durableCounts struct {
	DispatchIntents, ProviderAttempts, UsageAttempts, Invocations, Frames, Decisions              int
	ChildObservations, ChildCaptures, ChildDeliveries, PendingWakes, WorkOrigins, FrameDeliveries int
}

func readDurableCounts(ctx context.Context, l *ledger.Ledger) (durableCounts, error) {
	var out durableCounts
	tx, err := l.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	err = tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM dispatch_intents), (SELECT count(*) FROM provider_attempts), (SELECT count(*) FROM usage_attempts), (SELECT count(*) FROM work_invocations), (SELECT count(*) FROM conversation_frames), (SELECT count(*) FROM work_dispatch_decisions), (SELECT count(*) FROM child_result_observations), (SELECT count(*) FROM child_result_captures), (SELECT count(*) FROM child_result_deliveries), (SELECT count(*) FROM pending_wakes), (SELECT count(*) FROM work_origins), (SELECT count(*) FROM frame_deliveries)`).Scan(&out.DispatchIntents, &out.ProviderAttempts, &out.UsageAttempts, &out.Invocations, &out.Frames, &out.Decisions, &out.ChildObservations, &out.ChildCaptures, &out.ChildDeliveries, &out.PendingWakes, &out.WorkOrigins, &out.FrameDeliveries)
	return out, err
}

func providerTurnStarted(ctx context.Context, l *ledger.Ledger, operationID seam.OpaqueID) (bool, error) {
	tx, err := l.BeginRead(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Close()
	var raw sql.NullString
	err = tx.QueryRow(ctx, `SELECT session_json FROM provider_attempts WHERE operation_id=?`, string(operationID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !raw.Valid || raw.String == "" || raw.String == "null" {
		return false, nil
	}
	var session seam.ProviderSession
	if err := json.Unmarshal([]byte(raw.String), &session); err != nil {
		return false, err
	}
	return session.ProviderTurnID != "", nil
}

func waitFirstNativeTurn(ctx context.Context, l *ledger.Ledger, store *conversation.Store, producer *conversation.WorkProducer, origin, operation seam.OpaqueID) (seam.WorkInvocation, error) {
	deadline := time.NewTimer(90 * time.Second)
	tick := time.NewTicker(100 * time.Millisecond)
	defer deadline.Stop()
	defer tick.Stop()
	for {
		inv, err := store.ReadWorkInvocation(ctx, producer, origin)
		if err != nil {
			return seam.WorkInvocation{}, err
		}
		if inv.TerminalAt != nil {
			return inv, errors.New("first native sibling became terminal before queued-cancel admission")
		}
		started, err := providerTurnStarted(ctx, l, operation)
		if err != nil {
			return inv, err
		}
		if started {
			return inv, nil
		}
		select {
		case <-ctx.Done():
			return inv, ctx.Err()
		case <-deadline.C:
			return inv, errors.New("first native turn start timeout")
		case <-tick.C:
		}
	}
}

func detachParentAttachment(ctx context.Context, p *profile, parent seam.ConversationMutation) error {
	if parent.Attachment == nil {
		return nil
	}
	_, err := p.store.DetachConversation(ctx, seam.DetachConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: p.endpoint}, AttachmentID: parent.Attachment.AttachmentID, ExpectedAttachmentRevision: parent.Attachment.Revision})
	return err
}

func parentResourceValidator(ctx context.Context, tx *ledger.WriteTx, id seam.WorkProducerIdentity, expected int64) error {
	if tx == nil || id.ResourceID == "" || id.PrincipalID == "" || id.ConversationID == "" || id.StandingAgentID == "" || expected <= 0 {
		return errors.New("workcanary: invalid producer identity")
	}
	var command, action, op, trace, receipt, endpoint, conversation, raw string
	err := tx.QueryRow(ctx, `SELECT command_id,action,operation_id,trace_id,receipt_id,endpoint_id,conversation_id,result_json FROM conversation_actions WHERE receipt_id=?`, string(id.ResourceID)).Scan(&command, &action, &op, &trace, &receipt, &endpoint, &conversation, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("workcanary: producer receipt missing")
	}
	if err != nil {
		return err
	}
	want := ""
	if id.Kind == "conversation.new.receipt" {
		want = "new"
	} else if id.Kind == "conversation.resume.receipt" {
		want = "resume"
	} else {
		return errors.New("workcanary: unsupported producer receipt kind")
	}
	if action != want || receipt != string(id.ResourceID) || conversation != string(id.ConversationID) || command == "" || op == "" || trace == "" || endpoint == "" {
		return errors.New("workcanary: producer receipt does not name the parent")
	}
	var mutation seam.ConversationMutation
	if err := json.Unmarshal([]byte(raw), &mutation); err != nil {
		return err
	}
	if mutation.ReceiptID != id.ResourceID || mutation.Conversation.ConversationID != id.ConversationID || mutation.Conversation.StandingAgentID != id.StandingAgentID || mutation.CatalogRevision != expected {
		return errors.New("workcanary: parent resource changed")
	}
	var principal string
	if err := tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&principal); err != nil {
		return err
	}
	if principal != string(id.PrincipalID) {
		return errors.New("workcanary: producer principal changed")
	}
	return nil
}

func producerFor(ctx context.Context, p *profile, id seam.WorkProducerIdentity, rev int64) (*conversation.WorkProducer, error) {
	validator := func(ctx context.Context, tx *ledger.WriteTx, got seam.WorkProducerIdentity, want int64) error {
		if got != id || want != rev {
			return errors.New("workcanary: producer identity or revision changed")
		}
		return parentResourceValidator(ctx, tx, got, want)
	}
	tx, err := p.ledger.BeginWrite(ctx)
	if err != nil {
		return nil, err
	}
	if err = validator(ctx, tx, id, rev); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err = tx.Rollback(); err != nil {
		return nil, err
	}
	return p.store.NewWorkProducer(ctx, id, validator)
}
