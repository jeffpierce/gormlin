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

const (
	SchemaPolicyParksRead = seam.SchemaPolicyParksRead
	SchemaPolicyParkRule  = seam.SchemaPolicyParkRule
)

func init() {
	schemaTable[KindQuery][SchemaPolicyParksRead] = struct{}{}
	schemaTable[KindCommand][SchemaPolicyParkRule] = struct{}{}
	schemaTable[KindReply][SchemaPolicyParksRead] = struct{}{}
	schemaTable[KindReply][SchemaPolicyParkRule] = struct{}{}
}

func (r *Router) routePolicyParks(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Endpoint == nil || deps.Lanes == nil ||
		(env.Kind == KindQuery && deps.PolicyParks == nil) || (env.Kind == KindCommand && deps.PolicyParkRulings == nil) {
		r.replyError(env, seam.CodeRouteUnavailable, "Policy park authority is unavailable.", log)
		return
	}
	switch env.Kind {
	case KindQuery:
		r.routePolicyParksRead(env, deps, log)
	case KindCommand:
		r.routePolicyParkRule(env, deps, log)
	default:
		r.replyError(env, seam.CodeProtocolUnqualified, "Policy park request kind is invalid.", log)
	}
}

func (r *Router) routePolicyParksRead(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.PolicyParksReadRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) > 4096 || decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		request.SchemaVersion != SchemaPolicyParksRead || request.Limit < 0 || request.Limit > 100 {
		r.replyError(env, seam.CodeProtocolUnqualified, "Policy park read requires a valid page cursor.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		page, err := deps.PolicyParks.ReadPolicyParks(ctx, seam.PolicyParkQuery{
			After: request.After, Limit: request.Limit,
		})
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Policy parks could not be read.", log)
			return
		}
		body := seam.PolicyParksReadReply{SchemaVersion: SchemaPolicyParksRead, Page: page}
		kind, payload := OutboundWire(KindReply, SchemaPolicyParksRead, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func (r *Router) routePolicyParkRule(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.PolicyParkRuleRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) > 16*1024 || decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		request.SchemaVersion != SchemaPolicyParkRule || request.CommandID == "" || request.ParkID == "" || !validPolicyParkRuleShape(request) {
		r.replyError(env, seam.CodeProtocolUnqualified, "Policy park ruling requires an exact action and command identity.", log)
		return
	}
	command := seam.PolicyParkRulingCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: request.CommandID, Endpoint: *deps.Endpoint}, ParkID: request.ParkID, Action: request.Action,
		Raise: raisePatch(request.Raise), ObservedConfigRevision: request.ObservedConfigRevision}
	lane := seam.LaneCommand
	if request.Action == seam.PolicyParkCancel {
		lane = seam.LaneCancel
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
		defer cancel()
		receipt, err := deps.PolicyParkRulings.RulePolicyPark(ctx, command)
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "The policy park ruling could not be confirmed.", log)
			return
		}
		body := seam.PolicyParkRuleReply{SchemaVersion: SchemaPolicyParkRule, CommandID: request.CommandID, Receipt: receipt}
		kind, payload := OutboundWire(KindReply, SchemaPolicyParkRule, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// raisePatch is the configuration patch a raise ruling submits: the wire raise
// carries only the three limit rules, so nothing else can ride along.
func raisePatch(raise *seam.PolicyParkRaiseLimits) *seam.ConfigPatch {
	if raise == nil {
		return nil
	}
	return &seam.ConfigPatch{RequestLimit: raise.RequestLimit, TimeLimit: raise.TimeLimit, MoneyLimit: raise.MoneyLimit}
}

func validPolicyParkRuleShape(request seam.PolicyParkRuleRequest) bool {
	switch request.Action {
	case seam.PolicyParkSendOnce, seam.PolicyParkCancel:
		return request.Raise == nil
	case seam.PolicyParkRaise:
		if request.Raise == nil {
			return false
		}
		raise := request.Raise
		return (raise.RequestLimit != nil || raise.TimeLimit != nil) && !(raise.RequestLimit != nil && raise.TimeLimit != nil)
	default:
		return false
	}
}
