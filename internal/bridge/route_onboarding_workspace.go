package bridge

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	schemaTable[KindQuery][seam.OnboardingWorkspaceSchema] = struct{}{}
	schemaTable[KindCommand][seam.OnboardingWorkspaceSchema] = struct{}{}
	schemaTable[KindReply][seam.OnboardingWorkspaceSchema] = struct{}{}
}
func (r *Router) routeOnboardingWorkspace(env Envelope, deps Deps, log *slog.Logger) {
	chooser := deps.OnboardingWorkspace
	if chooser == nil || deps.Endpoint == nil || deps.Endpoint.EndpointID == "" || deps.Endpoint.PrincipalID == "" || deps.Endpoint.Generation < 1 || chooser.Owner() != deps.Endpoint.PrincipalID {
		r.replyError(env, seam.CodeRouteUnavailable, "The repository chooser is unavailable for this window.", log)
		return
	}
	var request struct {
		Action    string `json:"action"`
		CommandID string `json:"command_id,omitempty"`
	}
	if !decodeLocal(env.Payload, &request) || (env.Kind == KindQuery && request.Action != "read") || (env.Kind == KindCommand && (request.CommandID == "" || request.Action != "choose" && request.Action != "cancel")) {
		r.replyError(env, seam.CodeProtocolUnqualified, "Repository selection requires a qualified read, choose or cancel action.", log)
		return
	}
	if deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Host admission is unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	if request.Action == "cancel" {
		lane = seam.LaneCancel
	}
	ok, rejection := deps.Lanes.SubmitRecovery(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var result seam.WorkspaceSnapshot
		var err error
		switch request.Action {
		case "read":
			result, err = chooser.Read(ctx, request.CommandID)
		case "choose":
			result, err = chooser.Choose(ctx, request.CommandID)
		case "cancel":
			result, err = chooser.Cancel(ctx, request.CommandID)
		}
		if err != nil {
			r.replyError(env, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, seam.OnboardingWorkspaceSchema, env.CorrelationID, result)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
