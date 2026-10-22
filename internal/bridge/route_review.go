package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	schemaTable[KindQuery][seam.SchemaReviewQuery] = struct{}{}
	schemaTable[KindReply][seam.SchemaReviewQuery] = struct{}{}
	schemaTable[KindCommand][seam.SchemaReviewCommand] = struct{}{}
	schemaTable[KindReply][seam.SchemaReviewCommand] = struct{}{}
}

func (r *Router) routeReview(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Review == nil || deps.Endpoint == nil || !validEndpoint(*deps.Endpoint) || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Review authority is unavailable.", log)
		return
	}
	var query seam.ReviewQuery
	var command seam.ReviewCommand
	var target any = &query
	lane := seam.LaneDiagnostic
	if env.SchemaVersion == seam.SchemaReviewCommand {
		target, lane = &command, seam.LaneCommand
	}
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(target) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed review query.", log)
		return
	}
	endpoint := *deps.Endpoint
	action, proposalID := query.Action, query.ProposalID
	if env.SchemaVersion == seam.SchemaReviewCommand {
		action, proposalID = command.Action, command.ProposalID
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		started := time.Now()
		var reply any
		var err error
		if env.SchemaVersion == seam.SchemaReviewCommand {
			reply, err = deps.Review.Command(ctx, endpoint, command)
		} else {
			reply, err = deps.Review.Query(ctx, endpoint, query)
		}
		if err != nil {
			log.Warn("review request failed", "proposal_id", proposalID, "action", action, "command_id", command.CommandID, "cause", err.Error())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		log.Info("review request replied", "proposal_id", proposalID, "action", action, "command_id", command.CommandID, "duration_ms", time.Since(started).Milliseconds())
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
