package providermodels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const maxArguments = 1 << 20
const maxResult = 16 << 20

type request struct {
	Action              *string `json:"action"`
	Account             string  `json:"account,omitempty"`
	Route               string  `json:"route,omitempty"`
	Vendor              string  `json:"vendor,omitempty"`
	Model               string  `json:"model,omitempty"`
	Purpose             string  `json:"purpose,omitempty"`
	PurposeUnknownMatch string  `json:"purpose_unknown_match,omitempty"`
	Offset              int     `json:"offset,omitempty"`
	Limit               int     `json:"limit,omitempty"`
	FullDetail          bool    `json:"full_detail,omitempty"`
}

type errorReply struct {
	Code    seam.Code `json:"code"`
	Message string    `json:"message"`
}

func Handler(cfg Config) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if cfg.Lifetime == nil || cfg.Lifetime.Err() != nil || cfg.Store == nil || cfg.Providers == nil {
			return failed(seam.CodePolicyUnavailable, "provider model inventory authority is unavailable"), nil
		}
		if err := qualify(ctx, cfg, call); err != nil {
			return failed(seam.CodeConfigInvalid, err.Error()), nil
		}
		var p request
		if err := decode(call.Arguments, &p); err != nil {
			return failed(seam.CodeConfigInvalid, err.Error()), nil
		}
		if p.Action == nil || *p.Action != "list" {
			return failed(seam.CodeConfigInvalid, "provider_models requires action=list"), nil
		}
		if p.Offset < 0 || p.Limit < 0 || p.Limit > maxPageSize || p.PurposeUnknownMatch != "" && p.PurposeUnknownMatch != "include" && p.PurposeUnknownMatch != "exclude" {
			return failed(seam.CodeConfigInvalid, "provider_models pagination or purpose policy is invalid"), nil
		}
		if err := ctx.Err(); err != nil {
			return failed(seam.CodePolicyUnavailable, "provider model inventory listing was cancelled"), nil
		}
		result, err := list(ctx, cfg, listOptions{Account: p.Account, Route: p.Route, Vendor: p.Vendor, Model: p.Model, Purpose: p.Purpose,
			PurposeUnknownMatch: p.PurposeUnknownMatch, Offset: p.Offset, Limit: p.Limit, FullDetail: p.FullDetail})
		if err != nil {
			if cfg.Logger != nil {
				cfg.Logger.WarnContext(ctx, "provider model inventory listing unavailable", "module", "provider_models", "operation_id", tools.ExecutionContextFrom(ctx).OperationID, "cause", err.Error())
			}
			return failed(seam.CodePolicyUnavailable, err.Error()), nil
		}
		if err := ctx.Err(); err != nil {
			return failed(seam.CodePolicyUnavailable, "provider model inventory listing was cancelled"), nil
		}
		raw, err := json.Marshal(result)
		if err != nil || len(raw) > maxResult {
			return failed(seam.CodeConfigInvalid, "provider model inventory result exceeds its read bound"), nil
		}
		if cfg.Logger != nil {
			execution := tools.ExecutionContextFrom(ctx)
			cfg.Logger.InfoContext(ctx, "provider model inventory listed", "module", "provider_models", "operation_id", execution.OperationID, "configuration_revision", result.Revision, "account_count", len(result.Accounts), "route_count", routeCount(result.Accounts))
			for _, account := range result.Accounts {
				for _, route := range account.Routes {
					cfg.Logger.InfoContext(ctx, "provider model route listing observed", "module", "provider_models", "operation_id", execution.OperationID,
						"account_id", account.AccountID, "route_instance_id", route.RouteInstanceID, "route_generation", route.RouteGeneration,
						"configuration_revision", result.Revision, "listing_status", route.Listing.Status, "listing_cause", route.Listing.Cause,
						"latest_outcome", route.Listing.LatestOutcome, "latest_cause", route.Listing.LatestCause,
						"observation_id", route.Listing.ObservationID, "model_count", len(route.Listing.Models))
				}
			}
		}
		return tools.TextResult(string(raw)), nil
	}
}

func qualify(ctx context.Context, cfg Config, call tools.ToolCall) error {
	execution := tools.ExecutionContextFrom(ctx)
	if call.ID == "" || execution.OperationID == "" || execution.StandingAgentID == "" ||
		execution.AcceptedOrigin == nil || execution.AcceptedOrigin.Kind == "" || execution.ConfigRevision.IsZero() {
		return errors.New("accepted provider_models caller provenance is missing")
	}
	if execution.ToolCallID != "" && execution.ToolCallID != call.ID {
		return errors.New("host tool call coordinate does not match dispatch")
	}
	ep := execution.AcceptedOrigin.Endpoint
	if ep.EndpointID == "" || ep.Generation < 1 || ep.PrincipalID == "" {
		return errors.New("accepted provider_models endpoint is incomplete")
	}
	_, caller, accepted, err := cfg.Store.OpenMessageWorkProducer(ctx, cfg.Lifetime, execution.OperationID)
	if err != nil {
		return errors.New("accepted provider_models caller is unavailable")
	}
	if caller.PrincipalID != ep.PrincipalID || caller.ConversationID != execution.AcceptedOrigin.ConversationID ||
		caller.StandingAgentID != execution.StandingAgentID || accepted.ConversationID != execution.AcceptedOrigin.ConversationID ||
		accepted.StandingAgentID != execution.StandingAgentID || accepted.ConfigRevision.IsZero() ||
		accepted.ConfigRevision.String() != execution.ConfigRevision.String() {
		return errors.New("accepted provider_models caller provenance mismatch")
	}
	return nil
}

func decode(raw []byte, out *request) error {
	if len(raw) > maxArguments {
		return errors.New("provider_models arguments exceed 1 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return errors.New("invalid provider_models arguments")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("trailing provider_models arguments")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields["action"] == nil {
		return errors.New("provider_models requires action")
	}
	return nil
}

func failed(code seam.Code, message string) tools.ToolResult {
	r, err := tools.JSONResult(errorReply{Code: code, Message: message})
	if err != nil {
		r = tools.TextResult(fmt.Sprintf(`{"code":%q,"message":%q}`, code, message))
	}
	r.IsError = true
	return r
}

func routeCount(accounts []accountView) int {
	n := 0
	for _, account := range accounts {
		n += len(account.Routes)
	}
	return n
}
