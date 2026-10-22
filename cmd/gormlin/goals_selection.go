package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Commands and recovery resolve the same current saved conversation preference.
// An old inventory receipt is provenance, never the executable selection owner.
func goalContinuationSelection(authority *config.Authority, inventory *modeldiscovery.Authority,
	store *conversation.Store, endpoint seam.SurfaceEndpoint) func(context.Context, seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
	return func(ctx context.Context, target seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
		conversationID := target.Current.ConversationID
		preferences := conversationModelPreferences{config: authority, store: store, inventory: inventory}
		preference, err := preferences.ConversationAgentPreference(ctx, endpoint, conversationID)
		if err != nil {
			return seam.RouteModelCoordinate{}, 0, err
		}
		choice, err := store.ReadConversationModelChoice(ctx, endpoint, conversationID, preference)
		if err != nil {
			return seam.RouteModelCoordinate{}, 0, err
		}
		if choice.RouteModel == nil {
			return seam.RouteModelCoordinate{}, 0, fmt.Errorf("goal continuation has no exact saved conversation provider selection")
		}
		qualified, _, typed := routeModelChoiceReader(authority, inventory)(ctx,
			seam.ConfigRevisionInt(int64(choice.RouteModel.ConfigurationRevision)), *choice.RouteModel)
		if typed != nil {
			return seam.RouteModelCoordinate{}, 0, *typed
		}
		return qualified, qualified.ConfigurationRevision, nil
	}
}
