package conversation

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type dispatchOrigin struct {
	kind        string
	operationID seam.OpaqueID
	target      seam.ConversationCoordinate
	binding     seam.WorkBindingIntent
	routeModel  *seam.RouteModelCoordinate
	input       seam.Content
}

func (w *WorkDispatch) loadOrigin(ctx context.Context) (out dispatchOrigin, err error) {
	return loadOriginForIdentity(ctx, w.producer.identity, w.command.WorkOriginID)
}

func loadOriginForIdentity(_ context.Context, identity seam.WorkProducerIdentity, originID seam.OpaqueID) (out dispatchOrigin, err error) {
	work.mu.Lock()
	entry, ok := work.origins[originID]
	work.mu.Unlock()
	if !ok {
		slog.Debug("work origin not found", "module", "conversation", "work_origin_id", originID, "known", ok)
		return out, conversationMissing("work_origin_missing")
	}
	if entry.producer != identity {
		return out, admissionProtocol("work_origin_producer_mismatch", "The work origin belongs to a different producer.")
	}
	return entry.origin, nil
}

func (w *WorkDispatch) replay(ctx context.Context) (*seam.Accepted, error) {
	if err := w.pendingWorkRequestError(); err != nil {
		return nil, err
	}
	sequence := normalizedWorkSequence(w.command.Sequence)
	stored, latest, found, err := readWorkInvocationSequence(ctx, w.command.WorkOriginID, sequence)
	if err != nil {
		return nil, err
	}
	if !found && (latest == 0 || sequence > 1 && latest+1 == sequence) {
		// The prior invocation is the exact predecessor; this plan is the next
		// not-yet-admitted successor, not a replay of the original dispatch.
		return nil, nil
	}
	if !found {
		return nil, journalError(seam.CodeRouteUnavailable, "work_invocation_sequence_unknown", "The requested work invocation sequence is not retained in its chain.")
	}
	retained, marshalErr := json.Marshal(stored.Invocation.Command)
	if marshalErr != nil || stored.CommandJSON == "" || string(retained) != stored.CommandJSON {
		return nil, admissionProtocol("work_replay_evidence", "The retained work request cannot be qualified for replay.")
	}
	requested, marshalErr := json.Marshal(w.command)
	if marshalErr != nil {
		return nil, admissionProtocol("work_replay_request", "The requested work cannot be qualified for replay.")
	}
	if string(requested) != stored.CommandJSON {
		return nil, admissionConflict("work_replay_changed", "The work origin already has a different accepted request.")
	}
	w.store.log.Info("conversation.work.dispatch_replayed", "module", "conversation", "work_origin_id", w.command.WorkOriginID, "invocation_id", stored.Invocation.InvocationID, "operation_id", stored.Invocation.Accepted.OperationID, "outcome", "replayed")
	return &stored.Invocation.Accepted, nil
}
