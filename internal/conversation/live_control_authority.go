package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Qualify is the public short-transaction authority read used by live
// controls. Actor authorization and target qualification are separate: the
// actor operation is never substituted for target.OperationID.
func (s *Store) Qualify(ctx context.Context, actor seam.LiveControlActor, target seam.LiveControlTarget) (seam.LiveControlTarget, error) {
	if s == nil || s.ledger == nil {
		return seam.LiveControlTarget{}, admissionProtocol("live_control_store", "The live-control catalog is unavailable.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.LiveControlTarget{}, err
	}
	defer tx.Rollback()
	if err := validateLiveControlActorTx(ctx, tx, actor); err != nil {
		return seam.LiveControlTarget{}, err
	}
	dag, err := s.qualifyLiveControlTarget(ctx, tx, actor, target)
	if err != nil {
		return seam.LiveControlTarget{}, err
	}
	if err := tx.Commit(); err != nil {
		return seam.LiveControlTarget{}, err
	}
	if dag != nil {
		target.DAG = dag
	}
	return target, nil
}

func (s *Store) qualifyLiveControlTargetTx(ctx context.Context, tx *ledger.WriteTx, actor seam.LiveControlActor, target seam.LiveControlTarget) error {
	_, err := s.qualifyLiveControlTarget(ctx, tx, actor, target)
	return err
}

func (s *Store) qualifyLiveControlTarget(ctx context.Context, tx *ledger.WriteTx, actor seam.LiveControlActor, target seam.LiveControlTarget) (*seam.DAGWorkerTarget, error) {
	if err := validateLiveControlTarget(target); err != nil {
		return nil, err
	}
	if actor.PrincipalID == "" || actor.PrincipalID != target.PrincipalID {
		return nil, admissionConflict("live_control_target_principal", "The live-control target does not belong to the actor principal.")
	}
	accepted, durableOrigin, err := readAcceptedDispatch(ctx, tx, target.OperationID)
	if err != nil {
		return nil, err
	}
	attribution, view, err := readTargetUsage(ctx, tx, target.UsageAttemptID, target.OperationID)
	if err != nil {
		return nil, err
	}
	validationAccepted := accepted
	if view.PolicyAuthorization != nil && view.PolicyAuthorization.Provider != nil {
		if err = qualifyAcceptedPolicyProvider(ctx, tx, accepted, view); err != nil {
			return nil, err
		}
		if err = qualifyRetainedPolicyOverrides(ctx, tx, view); err != nil {
			return nil, err
		}
		// Only the compared runtime coordinate changes in this detached view.
		// Durable acceptance, settings, origin and all control identity stay original.
		validationAccepted.SelectedBinding = attribution.SelectedBinding
		validationAccepted.SelectedRouteModel = attribution.SelectedRouteModel
	}
	if err := matchAcceptedTarget(validationAccepted, durableOrigin, target); err != nil {
		return nil, err
	}
	if err := matchTargetUsage(validationAccepted, attribution, view, target); err != nil {
		return nil, err
	}
	if accepted.ProviderSnapshot != nil {
		if accepted.ProviderSnapshot.NativeHome != target.NativeHome ||
			accepted.ProviderSnapshot.EffectiveAuthClass != target.AuthClass {
			return nil, admissionConflict("live_control_accepted_provider", "The live-control target provider authority differs from accepted authority.")
		}
	}
	var dag *seam.DAGWorkerTarget
	if target.Origin.Work != nil {
		kind, originKind, err := readWorkProducerAuthority(ctx, tx, target.Origin.Work.WorkOriginID, target.Origin.Work.OriginOperationID, target.Origin.Work.Producer)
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
			qualified, err := s.qualifyWorkerTargetTx(ctx, tx, seam.DAGWorkerIdentity{
				OperationID: target.OperationID, StandingAgentID: target.Conversation.StandingAgentID,
				ConfigRevision: target.ConfigRevision, Origin: durableOrigin,
			})
			if err != nil {
				return nil, err
			}
			if target.DAG != nil && *target.DAG != qualified {
				return nil, admissionConflict("live_control_dag_target", "The live-control target does not match the qualified DAG worker.")
			}
			dag = &qualified
		} else if target.DAG != nil {
			return nil, admissionProtocol("live_control_dag_target", "A work origin without a DAG child provenance cannot carry a DAG target.")
		}
	} else if target.DAG != nil {
		return nil, admissionProtocol("live_control_dag_origin", "A DAG live-control target requires its accepted work origin.")
	}
	return dag, nil
}

func readWorkProducerKind(ctx context.Context, q catalogReader, originID, originOperation seam.OpaqueID, producer seam.WorkProducerIdentity) (string, error) {
	kind, _, err := readWorkProducerAuthority(ctx, q, originID, originOperation, producer)
	return kind, err
}

func readWorkProducerAuthority(ctx context.Context, q catalogReader, originID, originOperation seam.OpaqueID, producer seam.WorkProducerIdentity) (string, string, error) {
	var kind, originKind, resource, principal, standing, conversation, operation string
	err := q.QueryRow(ctx, `SELECT producer_kind,origin_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id,operation_id
		FROM work_origins WHERE work_origin_id=?`, string(originID)).Scan(&kind, &originKind, &resource, &principal, &standing, &conversation, &operation)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", admissionProtocol("live_control_work_origin_missing", "The accepted work origin is unavailable.")
	}
	if err != nil {
		return "", "", err
	}
	if originKind != "child" && originKind != "wake" {
		return "", "", admissionProtocol("live_control_work_origin_kind", "The accepted work origin kind is invalid.")
	}
	if kind != string(producer.Kind) || resource != string(producer.ResourceID) || principal != string(producer.PrincipalID) ||
		standing != string(producer.StandingAgentID) || conversation != string(producer.ConversationID) || operation != string(originOperation) {
		return "", "", admissionConflict("live_control_work_origin_scope", "The live-control work origin does not match its durable producer.")
	}
	return kind, originKind, nil
}

func requiresDAGWorkerQualifier(producerKind, originKind string) bool {
	return producerKind == "dag.run" && originKind == "child"
}

func matchAcceptedTarget(accepted seam.Accepted, origin seam.AcceptedOrigin, target seam.LiveControlTarget) error {
	durablePrincipal := origin.Endpoint.PrincipalID
	if origin.Work != nil {
		durablePrincipal = origin.Work.Producer.PrincipalID
	}
	targetOrigin := target.Origin
	// Endpoint is private on AcceptedOrigin's ordinary wire shape. A target
	// arriving through that DTO carries no endpoint; qualification restores the
	// durable wrapper value before comparing the authority-bearing fields.
	targetOrigin.Endpoint = origin.Endpoint
	if target.OperationID != accepted.OperationID || target.TraceID != accepted.TraceID || target.AcceptedCommandID != accepted.CommandID ||
		target.AcceptedReceiptID != accepted.ReceiptID || target.ConfigRevision.String() != accepted.ConfigRevision.String() ||
		target.Conversation != (seam.ConversationCoordinate{ConversationID: accepted.ConversationID, StandingAgentID: accepted.StandingAgentID, HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration}) ||
		target.MessageID != accepted.MessageID || target.MessageGeneration != accepted.MessageGeneration || target.Binding != accepted.SelectedBinding ||
		target.PrincipalID != durablePrincipal || !reflect.DeepEqual(targetOrigin, origin) {
		return admissionConflict("live_control_accepted_target", "The live-control target does not match the accepted dispatch.")
	}
	return nil
}

func readTargetUsage(ctx context.Context, q catalogReader, attemptID, operationID seam.OpaqueID) (seam.UsageAttribution, seam.UsageAttemptView, error) {
	var attribution seam.UsageAttribution
	var view seam.UsageAttemptView
	var attributionRaw, projectionRaw string
	err := q.QueryRow(ctx, `SELECT attribution_json,projection_json FROM usage_attempts WHERE attempt_id=? AND operation_id=?`, string(attemptID), string(operationID)).Scan(&attributionRaw, &projectionRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return attribution, view, admissionConflict("live_control_usage_missing", "The accepted live-control usage attribution is unavailable.")
	}
	if err != nil {
		return attribution, view, err
	}
	if len(attributionRaw) > maxJournalPayload || len(projectionRaw) > maxJournalPayload ||
		json.Unmarshal([]byte(attributionRaw), &attribution) != nil || json.Unmarshal([]byte(projectionRaw), &view) != nil {
		return attribution, view, admissionProtocol("live_control_usage", "The durable live-control usage attribution is invalid.")
	}
	return attribution, view, nil
}

func matchTargetUsage(accepted seam.Accepted, a seam.UsageAttribution, view seam.UsageAttemptView, target seam.LiveControlTarget) error {
	if a.AttemptID != target.UsageAttemptID || a.OperationID != target.OperationID || a.TraceID != target.TraceID || a.CommandID != accepted.CommandID ||
		a.MessageID != accepted.MessageID || a.MessageGeneration != accepted.MessageGeneration || a.ConversationID != accepted.ConversationID ||
		a.HeadID != accepted.ConversationHeadID || a.Generation != accepted.ExpectedConversationGeneration || a.StandingAgentID != accepted.StandingAgentID ||
		a.ConfigRevision.String() != accepted.ConfigRevision.String() || a.SelectedBinding != accepted.SelectedBinding ||
		target.CredentialReferenceID != a.CredentialReferenceID || target.CredentialGeneration != a.CredentialGeneration || target.CredentialSource != a.CredentialSource {
		return admissionConflict("live_control_usage_scope", "The live-control target is not the accepted usage attribution.")
	}
	if view.Attribution.AttemptID != "" && !reflect.DeepEqual(view.Attribution, a) {
		return admissionProtocol("live_control_usage_projection", "The live-control usage projection disagrees with its attribution.")
	}
	if target.Provider.Phase == seam.ProviderLiveRunning || target.Provider.CanSteer || target.Provider.Session.ProviderTurnID != "" {
		bound := view.ProviderSession
		if bound == nil {
			bound = a.ProviderSession
		}
		if bound == nil || bound.ProviderSessionID != target.Provider.Session.ProviderSessionID ||
			(target.Provider.Session.ProviderTurnID != "" && bound.ProviderTurnID != target.Provider.Session.ProviderTurnID) {
			return admissionConflict("live_control_native_scope", "The live-control native session is not the durable usage session.")
		}
	}
	return nil
}
