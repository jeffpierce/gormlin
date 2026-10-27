package conversation

import (
	"context"
	"errors"
	"log/slog"
	"reflect"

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

func (w *WorkDispatch) loadOrigin(ctx context.Context, q catalogReader) (out dispatchOrigin, err error) {
	return loadOriginForIdentityTx(ctx, q, w.producer.identity, w.command.WorkOriginID)
}

func loadOriginForIdentityTx(_ context.Context, _ catalogReader, identity seam.WorkProducerIdentity, originID seam.OpaqueID) (out dispatchOrigin, err error) {
	key, err := producerKey(identity)
	if err != nil {
		return out, err
	}
	work.mu.Lock()
	entry, ok := work.origins[originID]
	work.mu.Unlock()
	if !ok || entry.key != key {
		slog.Debug("work origin not found", "module", "conversation", "work_origin_id", originID, "known", ok)
		return out, conversationMissing("work_origin_missing")
	}
	return entry.origin, nil
}

func (w *WorkDispatch) replay(ctx context.Context, q catalogReader) (*seam.Accepted, error) {
	key, err := producerKey(w.producer.identity)
	if err != nil {
		return nil, err
	}
	var stored workInvocationStored
	if w.command.Sequence > 1 {
		stored, err = readLatestWorkInvocationTx(ctx, q, key, w.command.WorkOriginID, w.store.transcriptFiles)
	} else {
		stored, err = readWorkInvocationTx(ctx, q, key, w.command.WorkOriginID)
	}
	if err != nil {
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.UnderlyingCause.Type == "work_invocation_missing" {
			return nil, nil
		}
		return nil, err
	}
	if w.command.Sequence > 1 && stored.Invocation.Sequence+1 == w.command.Sequence {
		// The prior invocation is the exact predecessor; this plan is the next
		// not-yet-admitted successor, not a replay of the original dispatch.
		return nil, nil
	}
	if stored.Invocation.RequestDigest != w.digest || !reflect.DeepEqual(stored.Invocation.Command, w.command) {
		return nil, admissionConflict("work_dispatch_changed", "This work origin already has a different dispatch request.")
	}
	w.store.log.Info("conversation.work.dispatch_replayed", "module", "conversation", "work_origin_id", w.command.WorkOriginID, "invocation_id", stored.Invocation.InvocationID, "operation_id", stored.Invocation.Accepted.OperationID, "outcome", "replayed")
	return &stored.Invocation.Accepted, nil
}
