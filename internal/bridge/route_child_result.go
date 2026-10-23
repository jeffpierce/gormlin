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

const (
	SchemaChildResultNavigation      = seam.ChildResultNavigationSchema
	SchemaChildResultObservation     = "gormlin.conversation.child-result-observation.v1"
	SchemaChildResultCaptureRefusals = seam.ChildResultCaptureRefusalSchema
)

func init() {
	for _, schema := range []string{SchemaChildResultNavigation, SchemaChildResultObservation, SchemaChildResultCaptureRefusals} {
		schemaTable[KindQuery][schema] = struct{}{}
		schemaTable[KindReply][schema] = struct{}{}
	}
}

func (r *Router) routeChildResult(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Endpoint == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "The host endpoint is unavailable.", log)
		return
	}
	if len(env.Payload) > 4096 {
		r.replyError(env, seam.CodeProtocolUnqualified, "The child result request exceeds its identity bound.", log)
		return
	}
	// Page payloads cannot choose the actor, endpoint, source operation or child.
	var req struct {
		ResultID             seam.OpaqueID `json:"result_id"`
		ParentConversationID seam.OpaqueID `json:"parent_conversation_id,omitempty"`
		ParentMessageID      seam.OpaqueID `json:"parent_message_id,omitempty"`
		AfterSequence        int64         `json:"after_sequence,omitempty"`
		Limit                int           `json:"limit,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(&struct{}{}) != io.EOF || !validChildResultRequest(env.SchemaVersion, req) {
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed child result request.", log)
		return
	}
	endpoint := *deps.Endpoint
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		var out any
		var err error
		if env.SchemaVersion == SchemaChildResultCaptureRefusals && deps.ChildResultCaptureRefusals != nil {
			out, err = deps.ChildResultCaptureRefusals.ReadChildResultCaptureRefusals(ctx, seam.ChildResultCaptureRefusalRequest{Endpoint: endpoint,
				ParentConversationID: req.ParentConversationID, AfterSequence: req.AfterSequence, Limit: req.Limit})
		} else if env.SchemaVersion == SchemaChildResultObservation && deps.ChildResultObservations != nil {
			out, err = deps.ChildResultObservations.ReadChildResultObservation(ctx, seam.ChildResultObservationRequest{Endpoint: endpoint, ResultID: req.ResultID})
		} else if env.SchemaVersion == SchemaChildResultNavigation && deps.ChildResultNavigation != nil {
			out, err = deps.ChildResultNavigation.ReadChildResultNavigation(ctx, seam.ChildResultNavigationRequest{Endpoint: endpoint, ResultID: req.ResultID, ParentConversationID: req.ParentConversationID, ParentMessageID: req.ParentMessageID})
		} else {
			err = seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "The child result reader is unavailable."}
		}
		if err != nil {
			message := "The host could not authorize this child result read."
			var typed seam.TypedError
			if errors.As(err, &typed) && typed.Message != "" {
				message = typed.Message
			}
			log.Warn("child result read refused", "module", "bridge", "schema", env.SchemaVersion, "correlation_id", env.CorrelationID, "code", typedCode(err, seam.CodeRouteUnavailable))
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, message, log)
			return
		}
		raw, err := json.Marshal(out)
		if err != nil || len(raw) > 16<<20 {
			r.replyError(env, seam.CodeProtocolUnqualified, "The child result exceeds its read bound or could not be encoded.", log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, out)
		log.Info("child result read qualified", "module", "bridge", "schema", env.SchemaVersion, "correlation_id", env.CorrelationID, "result_id", req.ResultID, "parent_message_id", req.ParentMessageID, "parent_conversation_id", req.ParentConversationID)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func validChildResultRequest(schema string, req struct {
	ResultID             seam.OpaqueID `json:"result_id"`
	ParentConversationID seam.OpaqueID `json:"parent_conversation_id,omitempty"`
	ParentMessageID      seam.OpaqueID `json:"parent_message_id,omitempty"`
	AfterSequence        int64         `json:"after_sequence,omitempty"`
	Limit                int           `json:"limit,omitempty"`
}) bool {
	switch schema {
	case SchemaChildResultNavigation:
		return req.ResultID != "" && req.ParentConversationID != "" && req.ParentMessageID != "" && req.AfterSequence == 0 && req.Limit == 0
	case SchemaChildResultObservation:
		return req.ResultID != "" && req.ParentConversationID == "" && req.ParentMessageID == "" && req.AfterSequence == 0 && req.Limit == 0
	case SchemaChildResultCaptureRefusals:
		return req.ResultID == "" && req.ParentConversationID != "" && req.ParentMessageID == "" && req.AfterSequence >= 0 && req.Limit >= 0 && req.Limit <= 100
	default:
		return false
	}
}
