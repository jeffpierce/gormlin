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
	SchemaPolicyParksRead = "gormlin.policy_parks.read.v1"
	SchemaPolicyParkRule  = "gormlin.policy_park.rule.v1"
)

func init() {
	schemaTable[KindQuery][SchemaPolicyParksRead] = struct{}{}
	schemaTable[KindCommand][SchemaPolicyParkRule] = struct{}{}
	schemaTable[KindReply][SchemaPolicyParksRead] = struct{}{}
	schemaTable[KindReply][SchemaPolicyParkRule] = struct{}{}
}

type policyParksReadRequest struct {
	SchemaVersion string        `json:"schema_version"`
	CommandID     seam.OpaqueID `json:"command_id"`
	TraceID       seam.OpaqueID `json:"trace_id"`
	After         seam.OpaqueID `json:"after,omitempty"`
	Limit         int           `json:"limit,omitempty"`
}

type policyParkRuleRequest struct {
	SchemaVersion          string                `json:"schema_version"`
	CommandID              seam.OpaqueID         `json:"command_id"`
	TraceID                seam.OpaqueID         `json:"trace_id"`
	ParkID                 seam.OpaqueID         `json:"park_id"`
	Action                 seam.PolicyParkAction `json:"action"`
	Raise                  *seam.ConfigPatch     `json:"raise,omitempty"`
	ObservedConfigRevision uint64                `json:"observed_config_revision,omitempty"`
}

type policyParksReadReply struct {
	SchemaVersion string              `json:"schema_version"`
	CommandID     seam.OpaqueID       `json:"command_id"`
	TraceID       seam.OpaqueID       `json:"trace_id"`
	Page          seam.PolicyParkPage `json:"page"`
}

type policyParkRuleReply struct {
	SchemaVersion string                       `json:"schema_version"`
	CommandID     seam.OpaqueID                `json:"command_id"`
	TraceID       seam.OpaqueID                `json:"trace_id"`
	Receipt       seam.PolicyParkRulingReceipt `json:"receipt"`
}

func (r *Router) routePolicyParks(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Endpoint == nil || !validEndpoint(*deps.Endpoint) || deps.Lanes == nil ||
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
	var request policyParksReadRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) > 4096 || decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		request.SchemaVersion != SchemaPolicyParksRead || request.CommandID == "" || request.TraceID == "" || request.Limit < 0 || request.Limit > 100 {
		r.replyError(env, seam.CodeProtocolUnqualified, "Policy park read requires a command, trace and valid page cursor.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		page, err := deps.PolicyParks.ReadPolicyParks(ctx, seam.PolicyParkQuery{
			PrincipalID: deps.Endpoint.PrincipalID, After: request.After, Limit: request.Limit,
		})
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Policy parks could not be read.", log)
			return
		}
		body := policyParksReadReply{SchemaVersion: SchemaPolicyParksRead, CommandID: request.CommandID, TraceID: request.TraceID, Page: page}
		kind, payload := Outbound(KindReply, SchemaPolicyParksRead, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func (r *Router) routePolicyParkRule(env Envelope, deps Deps, log *slog.Logger) {
	var request policyParkRuleRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) > 16*1024 || decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		request.SchemaVersion != SchemaPolicyParkRule || request.CommandID == "" || request.TraceID == "" || request.ParkID == "" || !validPolicyParkRuleShape(request) {
		r.replyError(env, seam.CodeProtocolUnqualified, "Policy park ruling requires an exact action and command identity.", log)
		return
	}
	command := seam.PolicyParkRulingCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: request.CommandID, Endpoint: *deps.Endpoint}, ParkID: request.ParkID, Action: request.Action,
		Raise: request.Raise, ObservedConfigRevision: request.ObservedConfigRevision}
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
		body := policyParkRuleReply{SchemaVersion: SchemaPolicyParkRule, CommandID: request.CommandID, TraceID: request.TraceID, Receipt: receipt}
		kind, payload := Outbound(KindReply, SchemaPolicyParkRule, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func validPolicyParkRuleShape(request policyParkRuleRequest) bool {
	switch request.Action {
	case seam.PolicyParkSendOnce, seam.PolicyParkCancel:
		return request.Raise == nil
	case seam.PolicyParkRaise:
		if request.Raise == nil {
			return false
		}
		patch := request.Raise
		return (patch.RequestLimit != nil || patch.TimeLimit != nil) &&
			!(patch.RequestLimit != nil && patch.TimeLimit != nil) && patch.ExecRuntimes == nil && patch.Composer == nil &&
			patch.DebugModules == nil && patch.SkillsDirectories == nil && patch.StandingAgent == nil && patch.General == nil &&
			patch.PalaceToolFace == nil && patch.PalaceToolFaces == nil && patch.PalaceSimilarity == nil &&
			patch.PalaceProfiles == nil && patch.MCPServers == nil && patch.AccountShortname == nil &&
			patch.AccountFullInputWindow == nil && patch.AccountImageGeneration == nil
	default:
		return false
	}
}
