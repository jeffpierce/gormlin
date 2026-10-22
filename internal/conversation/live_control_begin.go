package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Begin records one intent. An exact command replay is resolved before
// target head, provider, or DAG freshness checks, so a GUI endpoint can
// rotate without changing the meaning of its retry. Current actor authorization
// is still required before any retained command is disclosed.
func (s *Store) Begin(ctx context.Context, req seam.LiveControlBegin) (out seam.LiveControlCommand, err error) {
	if err = validateLiveControlRequest(req); err != nil {
		return out, err
	}
	digest, err := liveControlDigest(req)
	if err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = validateLiveControlActorTx(ctx, tx, req.Actor); err != nil {
		return seam.LiveControlCommand{}, err
	}
	if out, err = loadLiveControlTx(ctx, tx, req.Actor, req.CommandID); err == nil {
		if out.Digest != digest || out.Action != req.Action || out.Text != req.Text || !sameLiveControlTarget(out.Target, req.Target) || !sameWaiter(out.Waiter, req.Waiter) {
			return seam.LiveControlCommand{}, admissionConflict("live_control_command_changed", "This live-control command identity already has a different request.")
		}
		out.Replayed = true
		return out, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return seam.LiveControlCommand{}, err
	}
	var used int
	if err = tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM operations WHERE command_id=?) + (SELECT count(*) FROM dispatch_intents WHERE command_id=?)`, string(req.CommandID), string(req.CommandID)).Scan(&used); err != nil {
		return seam.LiveControlCommand{}, err
	}
	if used != 0 {
		return seam.LiveControlCommand{}, admissionConflict("live_control_command_used", "This command identity already belongs to another operation.")
	}
	if req.Actor.PrincipalID != req.Target.PrincipalID {
		return out, admissionProtocol("live_control_principal", "The target belongs to another principal.")
	}
	qualificationErr := s.qualifyLiveControlTargetTx(ctx, tx, req.Actor, req.Target)
	if qualificationErr != nil {
		var typed seam.TypedError
		if !errors.As(qualificationErr, &typed) {
			return out, qualificationErr
		}
	}
	actorJSON, err := json.Marshal(req.Actor)
	if err != nil {
		return out, err
	}
	targetJSON, err := json.Marshal(req.Target)
	if err != nil {
		return out, err
	}
	now := time.Now().UTC()
	waiterJSON, err := marshalWaiter(req.Waiter)
	if err != nil {
		return out, err
	}
	out = seam.LiveControlCommand{CommandID: req.CommandID, ReceiptID: seam.NewOpaqueID(), OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), Digest: digest,
		Action: req.Action, Text: req.Text, Waiter: req.Waiter, Actor: req.Actor, OriginalActor: req.Actor, Target: req.Target,
		State: seam.LiveControlIntentRecorded, CreatedAt: now, UpdatedAt: now}
	_, err = tx.Exec(ctx, `INSERT INTO live_control_commands(command_id,receipt_id,control_operation_id,control_trace_id,principal_id,action,text,request_digest,actor_json,target_json,waiter_json,operation_id,usage_attempt_id,state,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		string(out.CommandID), string(out.ReceiptID), string(out.OperationID), string(out.TraceID), string(req.Actor.PrincipalID), string(req.Action), req.Text, digest,
		string(actorJSON), string(targetJSON), waiterJSON, string(req.Target.OperationID), string(req.Target.UsageAttemptID), out.State, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return seam.LiveControlCommand{}, err
	}
	if err = appendLiveControlTransition(ctx, tx, out, "", out.State, "intent_recorded", nil); err != nil {
		return seam.LiveControlCommand{}, err
	}
	if qualificationErr != nil {
		if err = recordLiveControlRefusal(ctx, tx, out, admissionErrorCause(qualificationErr)); err != nil {
			return seam.LiveControlCommand{}, err
		}
		out, err = loadLiveControlTx(ctx, tx, req.Actor, req.CommandID)
		if err != nil {
			return seam.LiveControlCommand{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return seam.LiveControlCommand{}, err
	}
	return out, nil
}
