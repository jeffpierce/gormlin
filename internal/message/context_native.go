package message

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) prepareNativeContext(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter, req seam.DispatchRequest) (seam.DispatchRequest, error) {
	a.mu.Lock()
	manual := job.op.forceContextSummary
	a.mu.Unlock()
	pressure := a.nativeContextPressure(ctx, job, req, manual)
	a.logNativeContextPressure(job, pressure)
	if pressure.trigger == "" {
		prepared, err := contextplan.Project(req, nil)
		if err == nil {
			a.logPreparedContext(job, req, prepared, nil, "dispatch")
		}
		return prepared, err
	}
	if req.Continuation == nil || req.Continuation.Decision.Mode != seam.ContinuationResume || req.Continuation.Decision.Session == nil {
		a.mu.Lock()
		job.op.forceContextSummary = false
		a.mu.Unlock()
		req.Keyframe += " | Native context compaction requested; there is no reusable provider session yet. This request initializes its native context from retained history."
		prepared, err := contextplan.Project(req, nil)
		if err == nil {
			a.logPreparedContext(job, req, prepared, nil, "dispatch")
		}
		return prepared, err
	}
	compactor, supported := adapter.(seam.NativeContextCompactor)
	if !supported || a.nativeContextCheckpoints == nil {
		return req, errors.New("the selected native route cannot retain provider-owned context compaction")
	}
	// Context preparation runs before normal usage admission attaches HostTools.
	// The accepted job already owns the frozen definitions; carry them into the
	// compactor so cold resume cannot clear the source thread's dynamic tools.
	req.HostTools = a.nativeHostTools(ctx, job, "")
	prior := req.Continuation.Decision
	source := *prior.Session
	compactorRequest, err := contextplan.Project(req, nil)
	if err != nil {
		return req, fmt.Errorf("project native compaction context: %w", err)
	}
	a.logPreparedContext(job, req, compactorRequest, nil, "native_compactor_request")
	result, err := compactor.CompactContext(ctx, compactorRequest)
	if err != nil {
		return req, fmt.Errorf("native context compaction was not confirmed: %w", err)
	}
	decision := result.Decision
	if decision.NativeHome != prior.NativeHome || decision.CredentialSource != prior.CredentialSource ||
		decision.SourceHead != prior.SourceHead || decision.SourceGeneration != prior.SourceGeneration {
		return req, errors.New("native compaction qualification changed the accepted account, home, or source head")
	}
	if decision.Mode == seam.ContinuationImport || decision.Mode == seam.ContinuationEmpty {
		if result.Observation != nil || decision.Session != nil || decision.NativeContextCheckpointID != "" {
			return req, errors.New("native import qualification returned conflicting compaction evidence")
		}
		control := *req.Continuation
		control.Decision = decision
		req.Continuation = &control
		a.mu.Lock()
		job.op.forceContextSummary = false
		a.mu.Unlock()
		req.Keyframe += " | The previous native thread could not be reused. No remote compaction was performed; this request initializes a fresh native context from retained host history."
		a.log.Info("message: native compaction selected canonical history import", "module", "message", "operation_id", job.op.operationID,
			"conversation_id", job.cmd.ConversationID, "mode", decision.Mode, "reason", decision.Reason)
		prepared, err := contextplan.Project(req, nil)
		if err == nil {
			a.logPreparedContext(job, req, prepared, nil, "dispatch")
		}
		return prepared, err
	}
	if decision.Mode != seam.ContinuationResume || decision.Session == nil || result.Observation == nil ||
		!reflect.DeepEqual(*decision.Session, source) || decision.SourceReceipt != prior.SourceReceipt ||
		decision.NativeContextCheckpointID != prior.NativeContextCheckpointID {
		return req, errors.New("native compaction returned an unqualified continuation decision")
	}
	observation := *result.Observation
	if observation.Session.ProviderSessionID != source.ProviderSessionID || observation.Session.ProviderTurnID == "" || observation.ItemID == "" || observation.ObservedAt.IsZero() {
		return req, errors.New("native context compaction returned incomplete or mismatched provider coordinates")
	}
	target := nativeCompactionTarget(job)
	control, failure := a.continuationControl(ctx, job, req.History, req.Credential, a.logWith(job.op.operationID, job.op.traceID))
	if failure != nil {
		return req, *failure
	}
	if control == nil || control.Decision.NativeContextCheckpointID == "" || control.Decision.NativeContextCheckpointID == prior.NativeContextCheckpointID {
		return req, errors.New("native compaction record was not selected for the current conversation head")
	}
	req.Continuation = control
	req.Keyframe = strings.ReplaceAll(req.Keyframe, "context trimmed: unknown", "native context compacted: provider-confirmed; checkpoint "+string(control.Decision.NativeContextCheckpointID))
	req.Keyframe += " | Native compaction has completed. Occupancy above describes the previous provider request; the next usage observation will refresh it."
	a.mu.Lock()
	job.op.forceContextSummary = false
	a.mu.Unlock()
	a.log.Info("message: native context compaction retained", "module", "message", "receipt", true, "operation_id", job.op.operationID,
		"conversation_id", target.ConversationID, "trigger", pressure.trigger,
		"checkpoint_id", control.Decision.NativeContextCheckpointID, "thread_id", observation.Session.ProviderSessionID,
		"turn_id", observation.Session.ProviderTurnID, "item_id", observation.ItemID)
	prepared, err := contextplan.Project(req, nil)
	if err == nil {
		a.logPreparedContext(job, req, prepared, nil, "dispatch")
	}
	return prepared, err
}
