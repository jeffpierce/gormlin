package gemini

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// dispatchObs is the provider.gemini module's record of one dispatch. It logs
// kinds, counts, sizes, ids, closed tokens and Google's sanitized error text;
// never instruction or transcript text, tool arguments, headers or keys.
// Every method is safe on a nil receiver.
type dispatchObs struct {
	log        *slog.Logger
	adapterLog *slog.Logger // without the dispatch keys, for lines that write their own
	debug      bool
	started    time.Time
	httpStatus int
	requestID  string
}

func (a *Adapter) newObs(ctx context.Context, req seam.DispatchRequest) *dispatchObs {
	var observationID seam.OpaqueID
	if req.RouteModel != nil {
		observationID = req.RouteModel.ObservationID
	}
	log := a.log.With("operation_id", req.Command.OperationID, "trace_id", req.Command.TraceID,
		"account_id", a.binding.AccountID, "route_instance_id", a.binding.RouteInstanceID,
		"route_generation", a.binding.RouteGeneration, "vendor_model_id", a.binding.VendorModelID,
		"model_observation_id", observationID, "config_revision", req.Command.ConfigRevision, "purpose", req.Purpose)
	return &dispatchObs{log: log, adapterLog: a.log, debug: log.Enabled(ctx, slog.LevelDebug), started: time.Now()}
}

func (o *dispatchObs) elapsedMS() int64 { return time.Since(o.started).Milliseconds() }

// preflightRefused is Warn so it is present without --debug: the receipt has
// the reason code only, and the detail lives here.
func (o *dispatchObs) preflightRefused(ctx context.Context, err error) {
	if o == nil {
		return
	}
	var refusal *provider.RequestRefusal
	if errors.As(err, &refusal) {
		o.log.InfoContext(ctx, "gemini request preflight refused", "receipt", true, "reason", refusal.Reason, "detail", refusal.Detail, "provider_effect", false)
		if refusal.Reason == "context_summary_thinking_control_unavailable" {
			o.log.InfoContext(ctx, "gemini context summary dispatch refused", "module", "provider.gemini",
				"receipt", true, "decision", "fail_context_summary_dispatch", "cause", refusal.Reason,
				"provider_effect", false)
		}
		return
	}
	o.log.ErrorContext(ctx, "gemini request preflight refused", "reason", "unnamed", "error", err.Error(), "provider_effect", false, "effect", "request not sent; encoder defect")
}

// planned reports the encoding decisions. Degradations (withheld media,
// omitted tools, folded instructions) are Warn; projection and conversions
// that the continuation contract requires are Info.
func (o *dispatchObs) planned(ctx context.Context, req seam.DispatchRequest, plan *requestPlan, stream bool, bodyBytes int) {
	if o == nil || plan == nil {
		return
	}
	kinds := make([]string, 0, len(plan.systemParts))
	for _, part := range plan.systemParts {
		kinds = append(kinds, part.kind)
	}
	decision, cause := "dispatch_provider_request", "accepted_request_setting"
	if req.Purpose == "context_compaction" {
		decision, cause = "dispatch_context_summary", plan.thinking.reason
		if req.ContextSummaryRetry {
			decision = "retry_context_summary"
		}
	}
	attrs := []any{"module", "provider.gemini", "receipt", true, "decision", decision, "cause", cause,
		"stream", stream, "purpose", req.Purpose, "requested_output_cap", req.MaxTokens, "wire_output_cap", plan.outputCap,
		"body_bytes", bodyBytes, "tool_count", plan.toolCount,
		"system_parts", strings.Join(kinds, ","), "system_folded", plan.systemFolded,
		"inline_media_user", plan.media.userParts, "inline_media_tool", plan.media.toolParts, "inline_media_bytes", plan.media.bytes,
		"thinking_observed", plan.thinking.observed, "thinking_control", plan.thinking.control, "effort", plan.thinking.effort,
		"thinking_level", plan.thinking.level, "include_thoughts", plan.thinking.thoughts,
		"thinking_decision", plan.thinking.decision, "thinking_reason", plan.thinking.reason}
	if plan.thinking.budget != nil {
		attrs = append(attrs, "thinking_budget", *plan.thinking.budget)
	}
	o.log.InfoContext(ctx, "gemini request dispatch", attrs...)
	plan.generated.Log(ctx, o.adapterLog, "gemini", req) // the line names operation, trace and account itself
	if p := plan.projection; p != (projectionStats{}) {
		o.log.InfoContext(ctx, "gemini history projection", "receipt", true, "decision_point", "continuation_scope",
			"foreign_signatures_dropped", p.foreignSignatures, "foreign_reasoning_dropped", p.foreignReasoning,
			"unsigned_thought_summaries_dropped", p.unsignedReasoning, "own_invalid_signatures_dropped", p.invalidSignatures,
			"empty_signature_carriers_dropped", p.emptyCarriers, "model_turn_media_not_sent_as_media", p.modelMedia,
			"own_signed_images_replayed", p.ownImages, "validator_bypass_notes", p.bypassSignatures)
	}
	for _, w := range plan.media.withheld {
		o.log.WarnContext(ctx, "gemini media withheld", "where", w.where, "kind", w.kind, "media_type", w.mediaType,
			"size", w.size, "reason", w.reason, "model_told", true, "effect", "media not sent to Gemini")
	}
	if plan.media.gifConverted > 0 {
		o.log.InfoContext(ctx, "gemini image converted", "receipt", true, "reason", "gif_not_accepted_by_gemini",
			"converted", plan.media.gifConverted, "sent_as", "image/png first frame")
	}
	if plan.toolsOmitted != "" {
		o.log.WarnContext(ctx, "gemini tools omitted", "reason", "model_has_no_function_calling", "note", plan.toolsOmitted, "effect", "agent cannot call tools on this model")
	}
	if plan.systemFolded {
		o.log.InfoContext(ctx, "gemini system instruction folded", "receipt", true, "reason", "model_has_no_system_instruction",
			"parts", len(plan.systemParts))
	}
	if o.debug {
		sizes := make([]any, 0, 2*len(plan.systemParts))
		for i, part := range plan.systemParts {
			sizes = append(sizes, part.kind+"_"+strconv.Itoa(i), part.bytes)
		}
		o.log.DebugContext(ctx, "gemini prepared request observation", "boundary", "prepared_request_before_transport",
			"contents_user", plan.contentsByRole["user"], "contents_model", plan.contentsByRole["model"],
			"system_part_bytes", slog.GroupValue(attrsToSlog(sizes)...))
	}
}

// received is the time-to-headers observation, written only with
// --debug=provider.gemini; the status and header request id are kept for the
// always-on "gemini dispatch ended" receipt.
func (o *dispatchObs) received(ctx context.Context, status int, requestID string) {
	if o == nil {
		return
	}
	o.httpStatus, o.requestID = status, requestID
	if o.debug {
		o.log.DebugContext(ctx, "gemini response received", "status", status, "request_id", requestID, "elapsed_ms", o.elapsedMS())
	}
}

func (o *dispatchObs) rejected(ctx context.Context, e *HTTPError, requestID string, overflowed bool) {
	if o == nil {
		return
	}
	attrs := []any{"status", e.Code, "google_status", e.GoogleStatus, "reason", e.Reason, "request_id", requestID,
		"quota_id", e.QuotaID, "quota_metric", e.QuotaMetric, "message", e.Message, "elapsed_ms", o.elapsedMS()}
	if e.RetryDelayMS != nil {
		attrs = append(attrs, "retry_delay_ms", *e.RetryDelayMS)
	}
	level := rejectionLevel(e.Code)
	if overflowed {
		level = slog.LevelInfo // classified as a context overflow, which logs its own INFO line
	}
	attrs = append(attrs, "receipt", level == slog.LevelInfo, "cause", "provider_rejected_request", "effect", "reply_not_produced")
	o.log.Log(ctx, level, "gemini request rejected", attrs...)
}

func (o *dispatchObs) transportFailed(ctx context.Context, err error) {
	if o == nil {
		return
	}
	if errors.Is(err, context.Canceled) {
		o.log.InfoContext(ctx, "gemini transport cancelled", "receipt", true, "cause", "context_canceled", "elapsed_ms", o.elapsedMS(), "provider_effect", "possible")
		return
	}
	o.log.WarnContext(ctx, "gemini transport failed", "cause", err.Error(), "elapsed_ms", o.elapsedMS(), "provider_effect", "possible", "effect", "turn failed; request may have reached Gemini")
}

func (o *dispatchObs) partRefused(ctx context.Context, refusal *protocolError) {
	if o == nil || refusal == nil || !refusal.hasPart {
		return
	}
	o.log.InfoContext(ctx, "gemini response part refused", "module", "provider.gemini", "receipt", true,
		"decision", "refuse_response_part", "cause", refusal.reason, "reason", refusal.reason,
		"part_index", refusal.partIndex, "has_inline_data", refusal.hasInlineData,
		"inline_mime_type", refusal.inlineMIMEType, "thought", refusal.thought,
		"signature_bytes", refusal.signatureBytes)
}

func (o *dispatchObs) ended(ctx context.Context, out seam.DispatchOutcome, tally streamTally, err error) {
	if o == nil {
		return
	}
	attrs := []any{"receipt", true, "terminal", out.TerminalEventType, "stop_reason", out.StopReason,
		"finish_reason", tally.finishReason, "tool_calls", len(out.ToolCalls), "chunks", tally.chunks,
		"text_parts", tally.textParts, "thought_parts", tally.thoughtParts, "signed_parts", tally.signedParts, "image_parts", tally.images,
		"thought_image_parts", tally.thoughtImages, "signed_thought_image_parts", tally.signedThoughtImages,
		"service_tier", tally.serviceTier, "failed", err != nil, "elapsed_ms", o.elapsedMS()}
	if o.httpStatus != 0 {
		attrs = append(attrs, "http_status", o.httpStatus, "request_id", o.requestID)
	}
	if len(out.Evidence) > 0 {
		// Gemini's responseId when the stream named one; it is the id on the receipt.
		attrs = append(attrs, "evidence_request_id", out.Evidence[0].ProviderRequestID)
	}
	if out.Failure != nil {
		attrs = append(attrs, "failure_code", out.Failure.Code, "failure_type", out.Failure.UnderlyingCause.Type,
			"failure_detail", out.Failure.UnderlyingCause.Message)
	}
	if refusal := tally.partFailure; refusal != nil && refusal.hasPart {
		attrs = append(attrs, "decision", "fail_unreadable_response", "cause", refusal.reason,
			"reason", refusal.reason, "part_index", refusal.partIndex,
			"has_inline_data", refusal.hasInlineData, "inline_mime_type", refusal.inlineMIMEType,
			"thought", refusal.thought, "signature_bytes", refusal.signatureBytes)
	}
	if err != nil {
		attrs = append(attrs, "error_cause", err.Error())
	}
	for _, key := range []string{"prompt_token_count", "candidates_token_count", "thoughts_token_count", "cached_content_token_count", "total_token_count"} {
		if value, ok := tally.facts[key]; ok {
			attrs = append(attrs, key, value)
		}
	}
	level := slog.LevelInfo
	// A cancel or an HTTP rejection already has its own line at its own level.
	if err != nil && ctx.Err() == nil && o.httpStatus == 0 {
		level = slog.LevelWarn
		attrs = append(attrs, "effect", "turn failed")
	}
	o.log.Log(ctx, level, "gemini dispatch ended", attrs...)
}

func attrsToSlog(pairs []any) []slog.Attr {
	out := make([]slog.Attr, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		key, _ := pairs[i].(string)
		out = append(out, slog.Any(key, pairs[i+1]))
	}
	return out
}
