package conversation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// WorkInvocationReader is a caller-owned transaction snapshot. These readers
// validate retained facts only; they grant no producer or execution capability.
type WorkInvocationReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

type QualifiedWorkInvocation struct {
	Invocation seam.WorkInvocation
	// A completed invocation with a handoff is a historical closeout, not the
	// terminal result of its work origin. Keep that distinction across the gap.
	Rollover *seam.ContextRollover
}

func ReadQualifiedWorkInvocationTx(ctx context.Context, q WorkInvocationReader, producer seam.WorkProducerIdentity, origin, operation seam.OpaqueID, fileStores ...*TranscriptFiles) (QualifiedWorkInvocation, error) {
	key, err := producerKey(producer)
	if err != nil {
		return QualifiedWorkInvocation{}, err
	}
	stored, err := readExactWorkInvocationTx(ctx, q, key, origin, operation, fileStores...)
	return qualifiedWorkInvocationTx(ctx, q, stored, err, fileStores...)
}

func ReadLatestQualifiedWorkInvocationTx(ctx context.Context, q WorkInvocationReader, producer seam.WorkProducerIdentity, origin seam.OpaqueID, fileStores ...*TranscriptFiles) (QualifiedWorkInvocation, error) {
	key, err := producerKey(producer)
	if err != nil {
		return QualifiedWorkInvocation{}, err
	}
	stored, err := readLatestWorkInvocationTx(ctx, q, key, origin, fileStores...)
	return qualifiedWorkInvocationTx(ctx, q, stored, err, fileStores...)
}

func qualifiedWorkInvocationTx(ctx context.Context, q catalogReader, stored workInvocationStored, err error, fileStores ...*TranscriptFiles) (QualifiedWorkInvocation, error) {
	if err != nil {
		return QualifiedWorkInvocation{}, err
	}
	if err = readOriginalWorkResultTx(ctx, q, &stored, fileStores...); err != nil {
		return QualifiedWorkInvocation{}, err
	}
	rollover, err := invocationRolloverTx(ctx, q, stored.Invocation.Accepted.OperationID)
	return QualifiedWorkInvocation{Invocation: stored.Invocation, Rollover: rollover}, err
}

func invocationRolloverTx(ctx context.Context, q catalogReader, operation seam.OpaqueID) (*seam.ContextRollover, error) {
	var command seam.OpaqueID
	err := q.QueryRow(ctx, "SELECT command_id FROM conversation_context_rollovers WHERE source_operation_id=?", operation).Scan(&command)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	record, err := readContextRolloverTx(ctx, q, command)
	if err == nil && record.SourceOperationID != operation {
		err = admissionProtocol("invocation_rollover_source", "The handoff does not name its exact source operation.")
	}
	return &record, err
}
