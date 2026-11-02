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

// The WebMCP operator surface (consent, interaction notice, site tools). The
// service behind deps.WebMCP owns every decision; this file only bounds,
// decodes, lanes and unwraps. Module browser.webmcp logs each answer receipt.
func init() {
	schemaTable[KindQuery][seam.SchemaWebMCPState] = struct{}{}
	for _, schema := range []string{seam.SchemaWebMCPConsentAnswer, seam.SchemaWebMCPInteractionAnswer, seam.SchemaWebMCPGrantForget} {
		schemaTable[KindCommand][schema] = struct{}{}
	}
	for _, schema := range []string{seam.SchemaWebMCPState, seam.SchemaWebMCPConsentAnswer, seam.SchemaWebMCPInteractionAnswer, seam.SchemaWebMCPGrantForget} {
		schemaTable[KindReply][schema] = struct{}{}
	}
}

// decodeWebMCPPayload reads exactly one JSON object into out, rejecting unknown
// fields and trailing data.
func decodeWebMCPPayload(raw json.RawMessage, out any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("trailing data after the payload")
	}
	return nil
}

// webMCPCall is one decoded request ready to run on a lane.
type webMCPCall func(ctx context.Context, op seam.WebMCPOperator) (any, error)

func decodeWebMCPCall(env Envelope) (call webMCPCall, commandID seam.OpaqueID, err error) {
	switch env.SchemaVersion {
	case seam.SchemaWebMCPState:
		var empty map[string]json.RawMessage
		if json.Unmarshal(env.Payload, &empty) != nil || empty == nil || len(empty) != 0 {
			return nil, "", errors.New("state takes the empty object")
		}
		return func(ctx context.Context, op seam.WebMCPOperator) (any, error) { return op.State(ctx) }, "", nil
	case seam.SchemaWebMCPConsentAnswer:
		var answer seam.WebMCPConsentAnswer
		if err := decodeWebMCPPayload(env.Payload, &answer); err != nil {
			return nil, "", err
		}
		return func(ctx context.Context, op seam.WebMCPOperator) (any, error) { return op.AnswerConsent(ctx, answer) }, answer.CommandID, nil
	case seam.SchemaWebMCPInteractionAnswer:
		var answer seam.WebMCPInteractionAnswer
		if err := decodeWebMCPPayload(env.Payload, &answer); err != nil {
			return nil, "", err
		}
		return func(ctx context.Context, op seam.WebMCPOperator) (any, error) {
			return op.AnswerInteraction(ctx, answer)
		}, answer.CommandID, nil
	default:
		var forget seam.WebMCPGrantForget
		if err := decodeWebMCPPayload(env.Payload, &forget); err != nil {
			return nil, "", err
		}
		return func(ctx context.Context, op seam.WebMCPOperator) (any, error) { return op.ForgetGrant(ctx, forget) }, forget.CommandID, nil
	}
}

func (r *Router) routeWebMCP(env Envelope, deps Deps, log *slog.Logger) {
	if deps.WebMCP == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Site tools are unavailable.", log)
		return
	}
	if len(env.Payload) > seam.WebMCPMaxBridgePayloadBytes {
		r.replyError(env, seam.CodeProtocolUnqualified, "Site tools request is too large.", log)
		return
	}
	call, commandID, err := decodeWebMCPCall(env)
	if err != nil {
		log.Warn("webmcp request refused", "module", string(seam.ModuleBrowserWebMCP), "schema", env.SchemaVersion, "cause", "malformed_request")
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed site tools request.", log)
		return
	}
	lane := seam.LaneCommand
	if env.SchemaVersion == seam.SchemaWebMCPState {
		lane = seam.LaneDiagnostic
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		started := time.Now()
		reply, err := call(ctx, deps.WebMCP)
		if err != nil {
			r.replyWebMCPError(env, commandID, err, log)
			return
		}
		if env.SchemaVersion != seam.SchemaWebMCPState {
			log.Info("webmcp operator answer", "module", string(seam.ModuleBrowserWebMCP), "receipt", true,
				"schema", env.SchemaVersion, "command_id", commandID, "elapsed_ms", time.Since(started).Milliseconds())
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// replyWebMCPError replies with the service's own code and cause. The message
// is WebMCPError.Error(): "<code> cause=<cause>[: detail]". Anything that is
// not a *seam.WebMCPError broke the operator contract and is reported as such.
func (r *Router) replyWebMCPError(env Envelope, commandID seam.OpaqueID, err error, log *slog.Logger) {
	var failure *seam.WebMCPError
	if !errors.As(err, &failure) {
		log.Error("webmcp operator returned an untyped error", "module", string(seam.ModuleBrowserWebMCP),
			"schema", env.SchemaVersion, "command_id", commandID, "error", err.Error())
		r.replyError(env, seam.CodeRouteUnavailable, "Site tools failed outside their contract.", log)
		return
	}
	log.Warn("webmcp operator refused", "module", string(seam.ModuleBrowserWebMCP), "receipt", true,
		"schema", env.SchemaVersion, "command_id", commandID, "code", string(failure.Code), "cause", failure.Cause)
	r.replyError(env, failure.Code, failure.Error(), log)
}
