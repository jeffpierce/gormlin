package main

import (
	"context"
	"log/slog"

	provanthropic "github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// routeTypeAnthropicAPIMessages is the API-key Messages route. It shares the
// codec with the subscription route but not its Claude Code identity block.
const routeTypeAnthropicAPIMessages = "RT-ANTHROPIC-API-MESSAGES"

// anthropicRouteIdentity returns the mandatory first system block for this
// route: the Claude Code identity the subscription OAuth credential requires,
// and nothing on the API-key route, where it would only make the model
// describe itself as the Claude Code CLI.
func anthropicRouteIdentity(binding seam.BindingCoordinate) string {
	if string(binding.RouteTypeID) == routeTypeAnthropicAPIMessages {
		return ""
	}
	return claudeCodeSystemPrompt
}

// logAnthropicRequestDecisions records every adjustment the request builder
// made to the accepted settings for this exact model. A setting left off or
// lowered is a WARN with its reason; the thinking shape is always recorded.
func logAnthropicRequestDecisions(log *slog.Logger, req seam.DispatchRequest, report provanthropic.BuildReport) {
	if log == nil {
		return
	}
	report.GeneratedImages.Log(context.Background(), log, "anthropic", req)
	ids := []any{"module", "provider.anthropic", "receipt", true, "operation_id", string(req.Command.OperationID),
		"trace_id", string(req.Command.TraceID), "account_id", string(req.Binding.AccountID),
		"route_type_id", string(req.Binding.RouteTypeID), "model_id", req.Binding.VendorModelID,
		"config_revision", req.Command.ConfigRevision.String()}
	if report.Omitted != (provanthropic.OmittedParts{}) {
		log.Info("anthropic history left out other providers' opaque parts", append(ids,
			"decision", "foreign_parts_omitted", "foreign_part_count", report.Omitted.ForeignParts,
			"empty_text_count", report.Omitted.EmptyText)...)
	}
	if report.MaxTokens.Clamped {
		log.Info("anthropic max_tokens lowered to the model's output limit", append(ids,
			"decision", "max_tokens_clamped", "max_tokens_requested", report.MaxTokens.Requested,
			"max_tokens_sent", report.MaxTokens.Sent, "output_token_limit", report.MaxTokens.OutputLimit)...)
	}
	if report.Temperature.Degraded() {
		log.Info("anthropic temperature setting not applied", append(ids,
			"decision", "temperature_omitted", "reason", report.Temperature.Reason,
			"temperature_requested", *report.Temperature.Requested)...)
	}
	thinking := report.Thinking
	if thinking.NotApplied {
		log.Info("anthropic thinking preference not applied", append(ids,
			"decision", "thinking_not_applied", "thinking_requested", thinking.Requested,
			"thinking_mode", thinking.Mode, "reason", thinking.Reason, "purpose", req.Purpose)...)
	}
	if report.Effort.Lowered() {
		log.Info("anthropic effort lowered for this request", append(ids,
			"decision", "effort_lowered", "reason", report.Effort.Reason, "purpose", req.Purpose,
			"effort_requested", report.Effort.Requested, "effort_sent", report.Effort.Sent,
			"max_tokens_sent", report.MaxTokens.Sent)...)
	}
	log.Info("anthropic request thinking applied", append(ids,
		"thinking_mode", thinking.Mode, "budget_tokens", thinking.BudgetTokens, "reason", thinking.Reason,
		"thinking_requested", thinking.Requested, "max_tokens_sent", report.MaxTokens.Sent,
		"effort_sent", report.Effort.Sent, "temperature_reason", report.Temperature.Reason, "purpose", req.Purpose,
		"route_identity_block", anthropicRouteIdentity(req.Binding) != "")...)
}
