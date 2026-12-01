package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/plan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaPlanState  = seam.SchemaPlanState
	SchemaPlanDecide = seam.SchemaPlanDecide
)

func init() {
	schemaTable[KindQuery][SchemaPlanState] = struct{}{}
	schemaTable[KindCommand][SchemaPlanDecide] = struct{}{}
	for _, schema := range []string{SchemaPlanState, SchemaPlanDecide} {
		schemaTable[KindReply][schema] = struct{}{}
	}
}

func decodeStrict(payload json.RawMessage, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return fmt.Errorf("trailing data")
	}
	return nil
}

// planTierSetter moves one conversation's explicit tier through the same
// revisioned config authority the composer's access control uses.
type planTierSetter struct {
	config seam.ConfigControl
	deps   Deps
}

func (t planTierSetter) SetConversationTier(ctx context.Context, conversationID string, tier *string, revision uint64) error {
	view, err := t.config.ReadConfig(ctx)
	if err != nil {
		return err
	}
	observed, has := view.General.ConversationPermissionTiers[conversationID]
	matches := (tier == nil && !has) || (tier != nil && has && string(observed) == *tier)
	if matches {
		return nil
	}
	if observed != seam.PermissionTierPlan || view.Revision != revision {
		return fmt.Errorf("approval is saved, but access changed since acceptance; no later access choice was overwritten. Set Access to the accepted return tier before resuming")
	}
	edit := seam.ConversationPermissionTierEdit{ConversationID: seam.OpaqueID(conversationID)}
	if tier != nil {
		value := seam.PermissionTier(*tier)
		edit.Tier = &value
	}
	receipt, err := t.config.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(),
		Patch: seam.ConfigPatch{ConversationPermissionTier: &edit}, Source: "plan", Endpoint: t.deps.Endpoint})
	if err != nil {
		return err
	}
	if receipt.Outcome != "applied" {
		return fmt.Errorf("%s (%s)", receipt.Message, receipt.Outcome)
	}
	if len(receipt.ConsumerErrors) > 0 {
		return fmt.Errorf("access setting saved but a consumer failed: %v", receipt.ConsumerErrors)
	}
	return nil
}

func (r *Router) routePlan(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Plan == nil || deps.Config == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Plans are unavailable.", log)
		return
	}
	if len(env.Payload) > 128<<10 {
		r.replyError(env, seam.CodeProtocolUnqualified, "Plan request is too large.", log)
		return
	}
	var run func(ctx context.Context) (any, error)
	lane := seam.LaneCommand
	switch env.SchemaVersion {
	case SchemaPlanState:
		var in seam.PlanStateRequest
		if decodeStrict(env.Payload, &in) != nil || in.ConversationID == "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "Plan read needs a conversation_id.", log)
			return
		}
		lane = seam.LaneDiagnostic
		run = func(ctx context.Context) (any, error) { return deps.Plan.Read(ctx, in.ConversationID) }
	case SchemaPlanDecide:
		var in plan.DecideInput
		if decodeStrict(env.Payload, &in) != nil || in.ConversationID == "" || in.ToolCallID == "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "Malformed plan decision.", log)
			return
		}
		run = func(ctx context.Context) (any, error) {
			return deps.Plan.Decide(ctx, in, planTierSetter{config: deps.Config, deps: deps}, planGoalMaker{deps: deps, log: log})
		}
	}
	ok, rejection := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		reply, err := run(ctx)
		if err != nil {
			if ctx.Err() != nil {
				if deps.Lanes.HostShutdownStarted() {
					log.Debug("plan request cancelled by host shutdown", "module", "plan", "schema", env.SchemaVersion,
						"cause", seam.HostShutdownCauseType, "correlation_id", env.CorrelationID, "receipt", true)
					r.replyHostShutdownCancellation(env, log)
					return
				}
				log.Info("plan request cancelled during reversible close", "module", "plan", "schema", env.SchemaVersion,
					"cause", "reversible_close", "error", err.Error(), "correlation_id", env.CorrelationID, "receipt", true)
				r.replyError(env, seam.CodeCancelled, "Plan request was cancelled while the application close remained reversible.", log)
				return
			}
			log.Warn("plan request did not settle", "module", "plan", "schema", env.SchemaVersion, "cause", err.Error())
			r.replyError(env, seam.CodeProtocolUnqualified, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
