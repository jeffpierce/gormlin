package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type workerRecoveryFacade struct {
	store seam.WorkerRecoveryStore
	dag   seam.DAGControl
}

// NewWorkerRecovery returns the message-owned recovery facade. Conversation
// qualification remains in store; DAG remains the owner of retry admission.
func NewWorkerRecovery(store seam.WorkerRecoveryStore, dag seam.DAGControl) seam.WorkerRecovery {
	return workerRecoveryFacade{store: store, dag: dag}
}

func (f workerRecoveryFacade) RecoverWorker(ctx context.Context, invocation seam.WorkerRecoveryInvocation) (seam.WorkerRecoveryReply, error) {
	var reply seam.WorkerRecoveryReply
	if ctx == nil || f.store == nil {
		return reply, errors.New("worker recovery store unavailable")
	}
	request, err := seam.DecodeWorkerRecoveryRequest(invocation.Call.Arguments)
	if err != nil {
		return reply, err
	}
	reply.Action = request.Action
	switch request.Action {
	case "inspect_native":
		reply, err = f.store.InspectNativeWorkerRecovery(ctx, invocation)
		reply.Action = request.Action
		return reply, err
	case "abandon_native":
		reply, err = f.store.AbandonNativeWorkerRecovery(ctx, invocation)
		reply.Action = request.Action
		return reply, err
	case "retry_native":
		if f.dag == nil {
			return reply, errors.New("worker recovery DAG authority unavailable")
		}
		command, err := f.store.QualifyWorkerRecoveryRetry(ctx, invocation)
		if err != nil {
			return reply, err
		}
		mutation, err := f.dag.ControlDAG(ctx, command)
		if mutation.CommandID != "" {
			reply.Retry = &mutation
		}
		if err != nil {
			return reply, err
		}
		reply.Retry = &mutation
		return reply, nil
	default:
		return reply, errors.New("unknown worker_recovery action")
	}
}
