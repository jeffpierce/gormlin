package review

import (
	"context"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func verifyCurrentReviewExecutionTx(ctx context.Context, _ *ledger.WriteTx, id seam.DAGWorkerIdentity, target seam.DAGWorkerTarget) error {
	if id.OperationID == "" || id.ToolCallID == "" || id.StandingAgentID != target.StandingAgentID ||
		id.ConfigRevision.IsZero() || id.Origin.Endpoint.PrincipalID != target.PrincipalID ||
		id.Origin.ConversationID != target.Child.ConversationID {
		return errors.New("review: current execution identity is incomplete")
	}
	accepted, savedOrigin, savedEndpoint, err := joinDispatchEvidence(ctx, id.OperationID)
	if err != nil {
		return err
	}
	if savedOrigin == nil {
		return errors.New("review: current execution receipt is invalid")
	}
	providedOrigin, wantOrigin := id.Origin, *savedOrigin
	providedEndpoint := providedOrigin.Endpoint
	providedOrigin.Endpoint, wantOrigin.Endpoint = seam.SurfaceEndpoint{}, seam.SurfaceEndpoint{}
	if !reflect.DeepEqual(providedOrigin, wantOrigin) || savedEndpoint.PrincipalID != target.PrincipalID ||
		(providedEndpoint.EndpointID != "" && providedEndpoint != savedEndpoint) ||
		(providedEndpoint.PrincipalID != "" && providedEndpoint.PrincipalID != savedEndpoint.PrincipalID) {
		return errors.New("review: current execution origin differs from its accepted receipt")
	}
	if accepted.OperationID != id.OperationID || accepted.State != seam.AcceptanceAccepted ||
		accepted.ConversationID != target.Child.ConversationID || accepted.StandingAgentID != target.StandingAgentID ||
		accepted.ConfigRevision.String() != id.ConfigRevision.String() {
		return errors.New("review: current execution acceptance differs from its host identity")
	}
	started, err := joinToolStarted(ctx, id.OperationID, id.ToolCallID)
	if err != nil {
		return err
	}
	if !started {
		return errors.New("review: current tool call has no durable tool.started frame")
	}
	return nil
}
