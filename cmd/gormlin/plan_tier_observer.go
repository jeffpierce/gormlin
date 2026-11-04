package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/plan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// watchPlanReturnTier records the explicit tier a conversation leaves when its
// own tier becomes Plan, whichever path made the change (composer, Admin,
// Discord, a watched-file edit). Approve restores exactly that tier; "" means
// the conversation had no explicit tier and follows the default again.
func watchPlanReturnTier(authority *config.Authority, service *plan.Service, log *slog.Logger) {
	if authority == nil {
		return
	}
	previous := seam.ClonePermissionTierMap(authority.Current().Config.ConversationPermissionTiers)
	authority.SubscribeConsumer("plan-return-tier", func(snapshot config.Snapshot) error {
		current := snapshot.Config.ConversationPermissionTiers
		for conversationID, tier := range current {
			if tier != seam.PermissionTierPlan || previous[conversationID] == seam.PermissionTierPlan {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := service.RecordReturnTier(ctx, conversationID, string(previous[conversationID]))
			cancel()
			if err != nil {
				log.Warn("plan return tier not recorded", "effect", "plan_return_permission_tier_not_restored", "module", "plan", "conversation_id", conversationID,
					"config_revision", snapshot.Revision, "cause", err.Error())
			}
		}
		previous = seam.ClonePermissionTierMap(current)
		return nil
	})
}
