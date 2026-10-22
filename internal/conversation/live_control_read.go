package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func loadLiveControlTx(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, actor seam.LiveControlActor, commandID seam.OpaqueID) (seam.LiveControlCommand, error) {
	var out seam.LiveControlCommand
	var action, text, digest, actorRaw, targetRaw, state, created, updated, resultRaw string
	var waiterRaw sql.NullString
	var receipt string
	err := q.QueryRow(ctx, `SELECT receipt_id,control_operation_id,control_trace_id,action,text,request_digest,actor_json,target_json,waiter_json,state,created_at,updated_at,COALESCE(result_json,'') FROM live_control_commands WHERE command_id=?`, string(commandID)).
		Scan(&receipt, &out.OperationID, &out.TraceID, &action, &text, &digest, &actorRaw, &targetRaw, &waiterRaw, &state, &created, &updated, &resultRaw)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal([]byte(actorRaw), &out.OriginalActor); err != nil {
		return out, fmt.Errorf("live control actor receipt: %w", err)
	}
	if err := json.Unmarshal([]byte(targetRaw), &out.Target); err != nil {
		return out, fmt.Errorf("live control target receipt: %w", err)
	}
	waiter, err := decodeWaiter(waiterRaw)
	if err != nil {
		return out, fmt.Errorf("live control waiter receipt: %w", err)
	}
	out.Waiter = waiter
	out.CommandID, out.ReceiptID, out.Action, out.Text, out.Digest, out.State = commandID, seam.OpaqueID(receipt), seam.LiveControlAction(action), text, digest, state
	if err := timeParse(&out.CreatedAt, created); err != nil {
		return out, err
	}
	if err := timeParse(&out.UpdatedAt, updated); err != nil {
		return out, err
	}
	out.Actor = actor
	if resultRaw != "" {
		var result seam.LiveControlResult
		if err := json.Unmarshal([]byte(resultRaw), &result); err != nil {
			return out, fmt.Errorf("live control result receipt: %w", err)
		}
		out.Result = &result
	}
	return out, nil
}

func timeParse(dst *time.Time, raw string) error {
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return err
	}
	*dst = parsed
	return nil
}

func (s *Store) Load(ctx context.Context, actor seam.LiveControlActor, commandID seam.OpaqueID) (seam.LiveControlCommand, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !boundedIdentity(string(actor.PrincipalID), 512) || !boundedIdentity(string(commandID), 512) {
		return seam.LiveControlCommand{}, admissionProtocol("live_control_identity", "The live-control lookup identity is invalid.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.LiveControlCommand{}, err
	}
	defer tx.Close()
	if err := validateLiveControlActorReadTx(ctx, tx, actor); err != nil {
		return seam.LiveControlCommand{}, err
	}
	command, err := loadLiveControlTx(ctx, tx, actor, commandID)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.LiveControlCommand{}, admissionProtocol("live_control_missing", "The live-control command was not found.")
	}
	if err != nil {
		return seam.LiveControlCommand{}, err
	}
	if command.OriginalActor.PrincipalID != actor.PrincipalID {
		return seam.LiveControlCommand{}, admissionProtocol("live_control_principal", "The live-control command belongs to another principal.")
	}
	return command, nil
}

func appendLiveControlTransition(ctx context.Context, tx *ledger.WriteTx, command seam.LiveControlCommand, from, to, kind string, result *seam.LiveControlResult) error {
	targetJSON, err := json.Marshal(command.Target)
	if err != nil {
		return err
	}
	var resultJSON any
	if result != nil {
		body, err := json.Marshal(result)
		if err != nil {
			return err
		}
		resultJSON = string(body)
	}
	_, err = tx.Exec(ctx, `INSERT INTO live_control_transitions(transition_id,command_id,from_state,to_state,kind,digest,text,target_json,result_json,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		string(seam.NewOpaqueID()), string(command.CommandID), from, to, kind, command.Digest, command.Text, string(targetJSON), resultJSON, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
