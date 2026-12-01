package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	if deps.Review == nil || deps.Endpoint == nil || deps.Lanes == nil {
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
	action, proposalID := string(query.Action), query.ProposalID
	if env.SchemaVersion == seam.SchemaReviewCommand {
		action, proposalID = string(command.Action), command.ProposalID
	}
	ok, rejection := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		started := time.Now()
		var reply any
		var err error
		attrs := []any{"proposal_id", proposalID, "action", action, "command_id", command.CommandID}
		if env.SchemaVersion == seam.SchemaReviewCommand {
			reply, err = deps.Review.Command(ctx, endpoint, command)
		} else {
			// A list names the run it was asked for and what it returned, so which
			// run a surface watched, and whether a proposal was listed, reads from the log.
			var observed seam.ReviewReply
			observed, err = deps.Review.Query(ctx, endpoint, query)
			reply = observed
			runID := query.RunID
			if runID == "" && observed.Proposal != nil {
				runID = observed.Proposal.RunID
			}
			attrs = append(attrs, "run_id", runID)
			if query.Action == "list" {
				attrs = append(attrs, "cursor", query.Cursor, "proposals", len(observed.Proposals), "has_more", observed.HasMore)
			}
		}
		if err != nil {
			if reviewStillLoading(err) {
				// The host waits up to 30 seconds; a longer load returns review_loading. The gate logs its timeout warning.
				log.Info("review request deferred: history still loading", append(attrs, "cause", err.Error(), "duration_ms", time.Since(started).Milliseconds())...)
			} else {
				log.Warn("review request failed", append(attrs, "cause", err.Error())...)
			}
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		log.Info("review request replied", append(attrs, "duration_ms", time.Since(started).Milliseconds())...)
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// reviewStillLoading reports the host's typed answer to a review request made
// before the retained runs were read (internal/review/load_gate.go).
func reviewStillLoading(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Type == "review_loading"
}
