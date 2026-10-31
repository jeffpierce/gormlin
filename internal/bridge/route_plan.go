package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/plan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaPlanState      = "gormlin.plan.state.v1"
	SchemaPlanDecide     = "gormlin.plan.decide.v1"
	SchemaPlanReturnTier = "gormlin.plan.return_tier.v1"
)

func init() {
	schemaTable[KindQuery][SchemaPlanState] = struct{}{}
	schemaTable[KindCommand][SchemaPlanDecide] = struct{}{}
	schemaTable[KindCommand][SchemaPlanReturnTier] = struct{}{}
	for _, schema := range []string{SchemaPlanState, SchemaPlanDecide, SchemaPlanReturnTier} {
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
	edit := seam.ConversationPermissionTierEdit{ConversationID: seam.OpaqueID(conversationID)}
	if tier != nil {
		value := seam.PermissionTier(*tier)
		edit.Tier = &value
	}
	receipt, err := t.config.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), ExpectedRevision: revision,
		Patch: seam.ConfigPatch{ConversationPermissionTier: &edit}, Source: "plan", Endpoint: t.deps.Endpoint})
	if err != nil {
		return err
	}
	if receipt.Outcome != "applied" {
		return fmt.Errorf("%s (%s)", receipt.Message, receipt.Outcome)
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
		var in struct {
			ConversationID string `json:"conversation_id"`
		}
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
			return deps.Plan.Decide(ctx, in, planTierSetter{config: deps.Config, deps: deps})
		}
	default:
		var in struct {
			ConversationID string `json:"conversation_id"`
			Tier           string `json:"tier"`
		}
		if decodeStrict(env.Payload, &in) != nil || in.ConversationID == "" || (in.Tier != "" && !seam.PermissionTier(in.Tier).Valid()) {
			r.replyError(env, seam.CodeProtocolUnqualified, "Malformed plan return tier.", log)
			return
		}
		run = func(ctx context.Context) (any, error) {
			return in, deps.Plan.RecordReturnTier(ctx, in.ConversationID, in.Tier)
		}
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		reply, err := run(ctx)
		if err != nil {
			log.Warn("plan request refused", "module", "plan", "schema", env.SchemaVersion, "cause", err.Error())
			r.replyError(env, seam.CodeProtocolUnqualified, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
