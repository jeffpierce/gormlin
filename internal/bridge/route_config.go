package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaConfigRead    = "gormlin.config.read.v1"
	SchemaConfigApply   = "gormlin.config.apply.v1"
	SchemaPolicySummary = "gormlin.policy.summary.v1"
)

func init() {
	schemaTable[KindCommand][SchemaConfigApply] = struct{}{}
	for _, schema := range []string{SchemaConfigRead, SchemaPolicySummary} {
		schemaTable[KindQuery][schema] = struct{}{}
	}
	for _, schema := range []string{SchemaConfigRead, SchemaConfigApply, SchemaPolicySummary} {
		schemaTable[KindReply][schema] = struct{}{}
	}
}

func (r *Router) routeConfig(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Config == nil || deps.Policy == nil || deps.Endpoint == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Request settings are unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		body, err := configRequest(ctx, env, deps)
		if err != nil {
			logRefusalContext(log, "config request rejected", err, seam.CodeConfigInvalid, "schema", env.SchemaVersion, "code", typedCode(err, seam.CodeConfigInvalid), "cause", err.Error())
			r.replyTypedError(env, err, seam.CodeConfigInvalid, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func configRequest(ctx context.Context, env Envelope, deps Deps) (any, error) {
	switch env.SchemaVersion {
	case SchemaConfigRead:
		// The query is optional: Admin and older callers send no payload.
		var query seam.ConfigReadQuery
		if len(bytes.TrimSpace(env.Payload)) > 0 {
			if err := json.Unmarshal(env.Payload, &query); err != nil {
				return nil, err
			}
		}
		view, err := deps.Config.ReadConfig(ctx)
		if err != nil {
			return nil, err
		}
		// Keep this input tuple identical to the tier frozen in message.Authority.send.
		conversationTier := view.General.ConversationPermissionTiers[string(query.ConversationID)]
		resolved, err := seam.ResolvePermissionTier(conversationTier, "", view.General.DefaultPermissionTier,
			seam.ConfigRevisionInt(int64(view.Revision)))
		if err != nil {
			return nil, fmt.Errorf("composer permission tier: %w", err)
		}
		view.ComposerPermissionTier = &resolved
		return view, nil
	case SchemaConfigApply:
		var command seam.ConfigApplyCommand
		if err := json.Unmarshal(env.Payload, &command); err != nil {
			return nil, err
		}
		command.Source, command.Endpoint = "admin", deps.Endpoint
		return deps.Config.ApplyConfig(ctx, command)
	case SchemaPolicySummary:
		var query seam.RequestPolicyQuery
		if err := json.Unmarshal(env.Payload, &query); err != nil {
			return nil, err
		}
		return deps.Policy.PolicySummary(ctx, query)
	}
	return nil, seam.TypedError{Code: seam.CodeConfigInvalid, Message: "Unknown settings request."}
}
