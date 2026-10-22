package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaAskUserPending = "gormlin.ask_user.pending.v1"
	SchemaAskUserAnswer  = "gormlin.ask_user.answer.v1"
)

func init() {
	schemaTable[KindQuery][SchemaAskUserPending] = struct{}{}
	schemaTable[KindCommand][SchemaAskUserAnswer] = struct{}{}
	schemaTable[KindReply][SchemaAskUserPending] = struct{}{}
	schemaTable[KindReply][SchemaAskUserAnswer] = struct{}{}
}

func (r *Router) routeAskUser(env Envelope, deps Deps, log *slog.Logger) {
	if deps.AskUser == nil || deps.Endpoint == nil || deps.Lanes == nil || deps.Endpoint.PrincipalID == "" {
		r.replyError(env, seam.CodeRouteUnavailable, "Questions are unavailable.", log)
		return
	}
	if len(env.Payload) > 16<<10 {
		r.replyError(env, seam.CodeProtocolUnqualified, "Question response is too large.", log)
		return
	}
	var answer askuser.Answer
	if env.SchemaVersion == SchemaAskUserAnswer {
		decoder := json.NewDecoder(bytes.NewReader(env.Payload))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&answer) != nil || decoder.Decode(new(any)) != io.EOF {
			r.replyError(env, seam.CodeProtocolUnqualified, "Malformed question response.", log)
			return
		}
	} else {
		var empty map[string]json.RawMessage
		if json.Unmarshal(env.Payload, &empty) != nil || empty == nil || len(empty) != 0 {
			r.replyError(env, seam.CodeProtocolUnqualified, "Question read takes no parameters.", log)
			return
		}
	}
	principal := deps.Endpoint.PrincipalID
	lane := seam.LaneDiagnostic
	if env.SchemaVersion == SchemaAskUserAnswer {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		var reply any
		if env.SchemaVersion == SchemaAskUserPending {
			reply = map[string]any{"questions": deps.AskUser.Pending(principal)}
		} else {
			result, err := deps.AskUser.Answer(principal, answer)
			if err != nil {
				log.Warn("ask_user response refused", "receipt", true, "question_id", answer.QuestionID,
					"command_id", answer.CommandID, "cause", err.Error())
				r.replyError(env, seam.CodeProtocolUnqualified, err.Error(), log)
				return
			}
			reply = result
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
