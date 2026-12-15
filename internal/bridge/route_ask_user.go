package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaAskUserPending = askuser.SchemaAskUserPending
	SchemaAskUserAnswer  = askuser.SchemaAskUserAnswer
)

func init() {
	schemaTable[KindQuery][SchemaAskUserPending] = struct{}{}
	schemaTable[KindCommand][SchemaAskUserAnswer] = struct{}{}
	schemaTable[KindReply][SchemaAskUserPending] = struct{}{}
	schemaTable[KindReply][SchemaAskUserAnswer] = struct{}{}
}

func (r *Router) routeAskUser(env Envelope, deps Deps, log *slog.Logger) {
	if deps.AskUser == nil || deps.Endpoint == nil || deps.Lanes == nil {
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
	lane := seam.LaneDiagnostic
	if env.SchemaVersion == SchemaAskUserAnswer {
		lane = seam.LaneCancel
	}
	ok, rejection := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		var reply any
		// The opt-in LAN viewer has no local operator identity. Its ordinary
		// questions keep working, but exact effects never cross that surface.
		remote := deps.SurfaceKind == "phone"
		if env.SchemaVersion == SchemaAskUserPending {
			pending := deps.AskUser.Pending
			if remote {
				pending = deps.AskUser.PendingForRemote
			}
			reply = askuser.PendingReply{Questions: pending()}
		} else {
			answerQuestion := deps.AskUser.Answer
			if remote {
				answerQuestion = deps.AskUser.AnswerFromRemote
			}
			result, err := answerQuestion(answer)
			if err != nil {
				log.Warn("ask_user response refused", "receipt", true, "question_id", answer.QuestionID,
					"command_id", answer.CommandID, "cause", err.Error())
				r.replyError(env, seam.CodeProtocolUnqualified, err.Error(), log)
				return
			}
			reply = result
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
