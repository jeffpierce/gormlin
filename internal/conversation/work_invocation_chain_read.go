package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type QualifiedWorkInvocation struct {
	Invocation seam.WorkInvocation
	// A completed invocation with a handoff is a historical closeout, not the
	// terminal result of its work origin. Keep that distinction across the gap.
	Rollover *seam.ContextRollover
}

func readQualifiedWorkInvocation(ctx context.Context, origin, operation seam.OpaqueID) (QualifiedWorkInvocation, error) {
	stored, err := readExactWorkInvocation(ctx, origin, operation)
	return qualifiedWorkInvocation(ctx, stored, err)
}

func readLatestQualifiedWorkInvocation(ctx context.Context, origin seam.OpaqueID) (QualifiedWorkInvocation, error) {
	stored, err := readLatestWorkInvocation(ctx, origin)
	return qualifiedWorkInvocation(ctx, stored, err)
}

func qualifiedWorkInvocation(ctx context.Context, stored workInvocationStored, err error) (QualifiedWorkInvocation, error) {
	if err != nil {
		return QualifiedWorkInvocation{}, err
	}
	if err = readOriginalWorkResult(ctx, &stored); err != nil {
		return QualifiedWorkInvocation{}, err
	}
	rollover, err := invocationRollover(ctx, stored.Invocation.Accepted.OperationID)
	return QualifiedWorkInvocation{Invocation: stored.Invocation, Rollover: rollover}, err
}

func invocationRollover(ctx context.Context, operation seam.OpaqueID) (*seam.ContextRollover, error) {
	command, found, err := joinRolloverCommandBySource(ctx, operation)
	if err != nil || !found {
		return nil, err
	}
	record, err := readContextRollover(ctx, command)
	if err == nil && record.SourceOperationID != operation {
		err = admissionProtocol("invocation_rollover_source", "The handoff does not name its exact source operation.")
	}
	return &record, err
}
