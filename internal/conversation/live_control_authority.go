package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Qualify is the public short-transaction authority read used by live
// controls. Actor authorization and target qualification are separate: the
// actor operation is never substituted for target.OperationID.
func (s *Store) Qualify(ctx context.Context, actor seam.LiveControlActor, target seam.LiveControlTarget) (seam.LiveControlTarget, error) {
	if s == nil {
		return seam.LiveControlTarget{}, admissionProtocol("live_control_store", "The live-control catalog is unavailable.")
	}
	if err := validateLiveControlActorTx(ctx, actor); err != nil {
		return seam.LiveControlTarget{}, err
	}
	dag, err := s.qualifyLiveControlTarget(ctx, actor, target)
	if err != nil {
		return seam.LiveControlTarget{}, err
	}
	if dag != nil {
		target.DAG = dag
	}
	return target, nil
}

func (s *Store) qualifyLiveControlTargetTx(ctx context.Context, actor seam.LiveControlActor, target seam.LiveControlTarget) error {
	_, err := s.qualifyLiveControlTarget(ctx, actor, target)
	return err
}

func (s *Store) qualifyLiveControlTarget(ctx context.Context, actor seam.LiveControlActor, target seam.LiveControlTarget) (*seam.DAGWorkerTarget, error) {
	if err := validateLiveControlTarget(target); err != nil {
		return nil, err
	}
	_, durableOrigin, err := readAcceptedDispatch(ctx, target.OperationID)
	if err != nil {
		return nil, err
	}
	if _, _, err := readTargetUsage(ctx, target.UsageAttemptID, target.OperationID); err != nil {
		return nil, err
	}
	var dag *seam.DAGWorkerTarget
	if target.Origin.Work != nil {
		kind, originKind, err := readWorkProducerAuthority(ctx, target.Origin.Work.WorkOriginID, target.Origin.Work.OriginOperationID, target.Origin.Work.Producer)
		if err != nil {
			return nil, err
		}
		requiresDAGWorker := requiresDAGWorkerQualifier(kind, originKind)
		s.log.Debug("conversation.live_control.target_source", "module", "conversation", "operation_id", safeLogID(target.OperationID),
			"work_origin_id", safeLogID(target.Origin.Work.WorkOriginID), "producer_kind", kind, "origin_kind", originKind,
			"requires_dag_worker", requiresDAGWorker)
		if requiresDAGWorker {
			if s.qualifyWorkerTargetTx == nil {
				return nil, admissionProtocol("live_control_dag_qualifier", "The DAG target qualifier is unavailable.")
			}
			qualified, err := s.qualifyWorkerTargetTx(ctx, seam.DAGWorkerIdentity{
				OperationID: target.OperationID, StandingAgentID: target.Conversation.StandingAgentID,
				ConfigRevision: target.ConfigRevision, Origin: durableOrigin,
			})
			if err != nil {
				return nil, err
			}
			dag = &qualified
		}
	}
	return dag, nil
}

func readWorkProducerKind(ctx context.Context, originID, originOperation seam.OpaqueID, producer seam.WorkProducerIdentity) (string, error) {
	kind, _, err := readWorkProducerAuthority(ctx, originID, originOperation, producer)
	return kind, err
}

func readWorkProducerAuthority(ctx context.Context, originID, originOperation seam.OpaqueID, producer seam.WorkProducerIdentity) (string, string, error) {
	factsMu.Lock()
	known, ok := workOriginsKnown[originID]
	factsMu.Unlock()
	if !ok {
		return "", "", admissionProtocol("live_control_work_origin_missing", "The accepted work origin is unavailable.")
	}
	return known.producerKind, known.originKind, nil
}

func requiresDAGWorkerQualifier(producerKind, originKind string) bool {
	return producerKind == "dag.run" && originKind == "child"
}

// readTargetUsage reads one provider attempt of an operation from the usage
// store, the in-process owner of attempt attribution and projection.
func readTargetUsage(ctx context.Context, attemptID, operationID seam.OpaqueID) (seam.UsageAttribution, seam.UsageAttemptView, error) {
	views, err := usageAttemptViews(ctx, operationID, attemptID)
	if err != nil {
		return seam.UsageAttribution{}, seam.UsageAttemptView{}, err
	}
	if len(views) == 1 {
		return views[0].Attribution, views[0], nil
	}
	return seam.UsageAttribution{}, seam.UsageAttemptView{}, admissionConflict("live_control_usage_missing", "The accepted live-control usage attribution is unavailable.")
}
