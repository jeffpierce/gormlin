package conversation

import (
	"context"
	"database/sql"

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

func ReadQualifiedWorkInvocationTx(ctx context.Context, q WorkInvocationReader, producer seam.WorkProducerIdentity, origin, operation seam.OpaqueID, _ ...*TranscriptFiles) (QualifiedWorkInvocation, error) {
	key, err := producerKey(producer)
	if err != nil {
		return QualifiedWorkInvocation{}, err
	}
	stored, err := readExactWorkInvocationTx(ctx, nil, key, origin, operation)
	return qualifiedWorkInvocationTx(ctx, nil, stored, err)
}

func ReadLatestQualifiedWorkInvocationTx(ctx context.Context, q WorkInvocationReader, producer seam.WorkProducerIdentity, origin seam.OpaqueID, _ ...*TranscriptFiles) (QualifiedWorkInvocation, error) {
	key, err := producerKey(producer)
	if err != nil {
		return QualifiedWorkInvocation{}, err
	}
	stored, err := readLatestWorkInvocationTx(ctx, nil, key, origin)
	return qualifiedWorkInvocationTx(ctx, nil, stored, err)
}

func qualifiedWorkInvocationTx(ctx context.Context, q catalogReader, stored workInvocationStored, err error, _ ...*TranscriptFiles) (QualifiedWorkInvocation, error) {
	if err != nil {
		return QualifiedWorkInvocation{}, err
	}
	if err = readOriginalWorkResultTx(ctx, q, &stored); err != nil {
		return QualifiedWorkInvocation{}, err
	}
	rollover, err := invocationRolloverTx(ctx, q, stored.Invocation.Accepted.OperationID)
	return QualifiedWorkInvocation{Invocation: stored.Invocation, Rollover: rollover}, err
}

func invocationRolloverTx(ctx context.Context, _ catalogReader, operation seam.OpaqueID) (*seam.ContextRollover, error) {
	command, found, err := joinRolloverCommandBySource(ctx, operation)
	if err != nil || !found {
		return nil, err
	}
	record, err := readContextRolloverTx(ctx, nil, command)
	if err == nil && record.SourceOperationID != operation {
		err = admissionProtocol("invocation_rollover_source", "The handoff does not name its exact source operation.")
	}
	return &record, err
}
