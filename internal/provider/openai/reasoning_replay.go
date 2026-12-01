package openai

import (
	"context"
	"log/slog"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// reasoningReplay records which saved reasoning parts a request carries and
// which it leaves out, by reason. Encrypted reasoning is sealed to the exact
// account, route and model that produced it (seam.ProviderPartState.Matches).
// A conversation moved to another model, account or route keeps its visible
// text and tool history and drops the old binding's reasoning, as
// anthropic.ProjectTranscriptHistory does for Claude thinking. The durable
// transcript is untouched; switching back replays that reasoning again.
// Counts, reason codes and binding coordinates only: never summary text or
// encrypted content.
type reasoningReplay struct {
	replayed      int
	omitted       map[string]int // reason code -> parts
	foreignFields map[string]int // differing binding coordinate -> parts
	foreignModels map[string]int // source vendor model -> parts (bounded)
	// images counts earlier model-produced images this request sends as
	// input_image; generated is the per-dispatch tally by form and reason
	// (request_generated_images.go).
	images    int
	generated provider.GeneratedImageReplay
	// toolImages: tool-result images sent or withheld on Chat Completions (chat_tool_images.go).
	toolImages chatToolImageReport
	// sentIDs: provider item ids this request sends back from history, so a
	// rejection that names one is attributed to it (rejection_detail.go).
	sentIDs map[string]bool
}

func (r *reasoningReplay) sent(id string) {
	if id == "" {
		return
	}
	if r.sentIDs == nil {
		r.sentIDs = map[string]bool{}
	}
	r.sentIDs[id] = true
}

const maxForeignModels = 8

// admit decides one reasoning block. It returns true only for this exact
// binding's encrypted continuation on the Responses endpoint; that part is
// replayed unchanged and still validated by encodeReasoningContinuation.
func (r *reasoningReplay) admit(block seam.ContentBlock, binding seam.BindingCoordinate, responses bool) bool {
	part := block.ProviderPart
	switch {
	case part == nil:
		// Summary-only reasoning (Ollama thinking, an unsealed item): there is
		// no continuation value, and summaries are never sent as text.
		r.omit("unsigned")
	case part.Format != seam.OpenAIEncryptedReasoningV1:
		r.omit("unsupported_format")
	case !part.Matches(binding):
		r.omit("foreign_target")
		r.foreign(part.Binding, binding)
	case !responses:
		r.omit("chat_completions_route")
	case rejectedReplayItem(binding.AccountID, block.ProviderItemID):
		// OpenAI refused this exact item when it was replayed before
		// (rejection_detail.go); sending it again would fail the turn again.
		r.omit("provider_rejected_item")
	default:
		r.replayed++
		r.sent(block.ProviderItemID)
		return true
	}
	return false
}

// attached counts continuation material carried on a text or tool call block,
// such as a Gemini thought signature. Neither OpenAI endpoint has a place for
// it: the visible text or call is sent and the part is counted, never lost
// silently. OpenAI itself only attaches parts to reasoning blocks.
func (r *reasoningReplay) attached(block seam.ContentBlock) {
	if block.ProviderPart != nil {
		r.omit("non_reasoning_part")
	}
}

func (r *reasoningReplay) omit(reason string) {
	if r.omitted == nil {
		r.omitted = map[string]int{}
	}
	r.omitted[reason]++
}

// foreign tallies which coordinates differ, mirroring Matches field for field.
func (r *reasoningReplay) foreign(from, to seam.BindingCoordinate) {
	if r.foreignFields == nil {
		r.foreignFields, r.foreignModels = map[string]int{}, map[string]int{}
	}
	diff := func(name string, differs bool) {
		if differs {
			r.foreignFields[name]++
		}
	}
	diff("model_binding_id", to.ModelBindingID != "" && from.ModelBindingID != to.ModelBindingID)
	diff("account_id", from.AccountID != to.AccountID)
	diff("route_instance_id", from.RouteInstanceID != to.RouteInstanceID)
	diff("route_type_id", from.RouteTypeID != to.RouteTypeID)
	diff("vendor_model_id", from.VendorModelID != to.VendorModelID)
	diff("execution_mode", from.ExecutionMode != to.ExecutionMode)
	model := safeKind(from.VendorModelID)
	if _, seen := r.foreignModels[model]; !seen && len(r.foreignModels) >= maxForeignModels {
		model = "other"
	}
	r.foreignModels[model]++
}

func (r reasoningReplay) omittedTotal() int {
	total := 0
	for _, n := range r.omitted {
		total += n
	}
	return total
}

// logReasoningOmissions is the Warn-level record of reasoning left out of a
// request that has passed every local preflight and is going on the wire. It
// is present without --debug, once per dispatch, on both endpoints.
func (a *Adapter) logReasoningOmissions(ctx context.Context, req seam.DispatchRequest, r reasoningReplay) {
	total := r.omittedTotal()
	if total == 0 {
		return
	}
	reasons := make([]string, 0, len(r.omitted))
	for reason := range r.omitted {
		reasons = append(reasons, reason)
	}
	sort.Strings(reasons)
	attrs := []any{"operation_id", req.Command.OperationID, "trace_id", req.Command.TraceID,
		"command_id", req.Command.CommandID, "account_id", req.Binding.AccountID,
		"route_instance_id", req.Binding.RouteInstanceID, "route_generation", req.Binding.RouteGeneration,
		"vendor_model_id", req.Binding.VendorModelID, "config_revision", req.Command.ConfigRevision,
		"decision", "omit_from_replay", "reason", strings.Join(reasons, ","),
		"omitted_count", total, "replayed_count", r.replayed,
		"omitted_by_reason", slog.GroupValue(attrsToSlog(sortedAttrs(r.omitted, nil))...)}
	if len(r.foreignFields) > 0 {
		attrs = append(attrs, "foreign_fields", slog.GroupValue(attrsToSlog(sortedAttrs(r.foreignFields, nil))...),
			"foreign_source_models", slog.GroupValue(attrsToSlog(sortedAttrs(r.foreignModels, nil))...))
	}
	a.log.InfoContext(ctx, "openai history omitted non-replayable reasoning parts", append(attrs, "receipt", true)...)
}
