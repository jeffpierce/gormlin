package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// dispatchStatesTx reports the conversation's active in-process operations.
// At most one may be active; two is an invalid journal, named explicitly
// instead of silently choosing an owner.
func dispatchStatesTx(ctx context.Context, _ *ledger.ReadTx, coord seam.AttachmentCoordinate) ([]seam.DispatchStateView, error) {
	active := activeIntentsFor(string(coord.ConversationID))
	views := make([]seam.DispatchStateView, 0, len(active))
	for _, in := range active {
		view := seam.DispatchStateView{OperationID: seam.OpaqueID(in.OperationID), CommandID: seam.OpaqueID(in.CommandID),
			State: in.State, Active: in.Active, ExpectedHeadID: seam.OpaqueID(in.ExpectedHeadID),
			ExpectedGeneration: int(in.ExpectedGeneration), AcceptedAt: in.AcceptedAt, EffectStartedAt: in.EffectStartedAt}
		var origin struct {
			Endpoint seam.SurfaceEndpoint `json:"endpoint"`
		}
		if err := json.Unmarshal([]byte(in.OriginJSON), &origin); err != nil {
			return nil, fmt.Errorf("dispatch state %s: invalid saved origin", view.OperationID)
		}
		if origin.Endpoint.EndpointID == "" || origin.Endpoint.Generation < 1 {
			return nil, fmt.Errorf("dispatch state %s: saved endpoint coordinate missing", view.OperationID)
		}
		// Ownership describes the current execution incarnation; the accepted
		// origin stays immutable when a claim moves execution elsewhere.
		owner := origin.Endpoint
		claimed, hasClaim, err := policyExecutionEndpointTx(ctx, nil, view.OperationID)
		if err != nil {
			return nil, fmt.Errorf("dispatch state %s: current executor qualification failed: %w", view.OperationID, err)
		}
		if hasClaim {
			if !validPolicyExecutorEndpoint(owner) || claimed.PrincipalID != owner.PrincipalID {
				return nil, policyParkMalformed("dispatch_state_executor_provenance_mismatch", nil)
			}
			if _, err := endpointStateTx(ctx, nil, claimed); err != nil {
				return nil, err
			}
			owner = claimed
		}
		view.OwningEndpointID = owner.EndpointID
		view.OwningEndpointGeneration = owner.Generation
		view.SameEndpoint = owner == coord.Endpoint
		views = append(views, view)
	}
	if len(views) > 1 {
		return nil, journalError(seam.CodeProtocolUnqualified, "multiple_active_dispatches", "The conversation has conflicting retained dispatch owners.")
	}
	return views, nil
}
