package message

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolload"
)

var _ seam.UsageContextEstimator = (*Authority)(nil)

// EstimateNextRequest counts a detached provider view, never the canonical
// archive. It admits no operation and cannot inspect unseen native context.
func (a *Authority) EstimateNextRequest(ctx context.Context, target seam.ContextWindowTarget) (seam.ContextRequestEstimate, error) {
	return a.estimateNext(ctx, target, nil)
}

// estimateNext also gives StartWindows the projected body and advertised
// catalog separately so it can resize the guide and predict tool delivery
// for each listed route without reading the transcript again.
func (a *Authority) estimateNext(ctx context.Context, target seam.ContextWindowTarget, counted *startSize) (seam.ContextRequestEstimate, error) {
	fail := func(reason seam.ContextRequestEstimateReason) (seam.ContextRequestEstimate, error) {
		if err := ctx.Err(); err != nil {
			return seam.ContextRequestEstimate{}, err
		}
		a.logWith("", "").Debug("message: next-request estimate unavailable", "decision_point", "next_request_estimate",
			"conversation_id", target.ConversationID, "reason", reason)
		return seam.ContextRequestEstimate{}, seam.ContextRequestEstimateUnavailableError{Reason: reason}
	}
	failWarn := func(reason seam.ContextRequestEstimateReason) (seam.ContextRequestEstimate, error) {
		if err := ctx.Err(); err != nil {
			return seam.ContextRequestEstimate{}, err
		}
		a.logWith("", "").Warn("message: next-request estimate rejected", "decision_point", "next_request_estimate",
			"conversation_id", target.ConversationID, "cause", reason)
		return seam.ContextRequestEstimate{}, seam.ContextRequestEstimateUnavailableError{Reason: reason}
	}
	mode, binding, valid := estimateTarget(target)
	coordinates, ok := a.store.(seam.ConversationCoordinateReader)
	if !valid || !ok {
		return fail(seam.ContextEstimateTargetUnavailable)
	}
	if a.contextEstimateActive(target.ConversationID) {
		return fail(seam.ContextEstimateActiveOperation)
	}
	conversation, err := coordinates.ReadConversationCoordinate(ctx, target.ConversationID)
	if err != nil || conversation.ConversationID != target.ConversationID || conversation.StandingAgentID == "" {
		return fail(seam.ContextEstimateTargetUnavailable)
	}
	revision, general, err := a.readContextBudgetConfig(ctx)
	if err != nil || revision.String() == "" {
		return fail(seam.ContextEstimateConfigurationChanged)
	}
	cmd := seam.SendCommand{ConversationID: conversation.ConversationID, StandingAgentID: conversation.StandingAgentID,
		ConversationHeadID: conversation.HeadID, ExpectedConversationGeneration: conversation.Generation, ExecutionMode: mode,
		ModelBindingID: binding.ModelBindingID, RouteModel: target.RouteModel}
	definition, typed := a.resolveStandingAgent(ctx, revision, &cmd)
	if typed != nil {
		return fail(seam.ContextEstimatePreparationUnavailable)
	}
	_, defs, roleErr := a.admitRole(conversation.StandingAgentID, definition)
	if roleErr != nil {
		return fail(seam.ContextEstimatePreparationUnavailable)
	}
	id := conversation.ConversationID
	var checkpoint *seam.ContextCheckpoint
	if mode != seam.ExecutionModeNativeAgent {
		if reader, supported := a.store.(seam.ContextCheckpointProjectionReader); supported {
			checkpoint, err = reader.ReadContextCheckpointProjection(ctx, conversation)
			if err != nil {
				return seam.ContextRequestEstimate{}, err
			}
		} else if _, usesCheckpoints := a.store.(seam.ContextCheckpointStore); usesCheckpoints {
			return fail(seam.ContextEstimateCheckpointUnavailable)
		}
	} else if reader, ok := a.store.(interface {
		LoadTranscriptMetadata(context.Context, seam.OpaqueID) (seam.Transcript, error)
	}); ok {
		meta, err := reader.LoadTranscriptMetadata(ctx, id)
		if err != nil {
			a.logWith("", "").Warn("message: next-request estimate metadata read failed", "decision_point", "next_request_estimate", "conversation_id", id, "cause", err)
			return failWarn(seam.ContextEstimatePreparationUnavailable)
		}
		if !estimateCoordinateMatches(meta, conversation) {
			return failWarn(seam.ContextEstimateCoordinateChanged)
		}
		if nativeContextRetained(meta) {
			a.logWith("", "").Debug("message: next-request estimate native context retained", "decision_point", "next_request_estimate", "conversation_id", id, "cause", seam.ContextEstimateNativeContextUnavailable)
			return fail(seam.ContextEstimateNativeContextUnavailable)
		}
	}
	floor, checkpointID, floorCause := savedHistoryFloor(id, checkpoint, nil)
	if mode == seam.ExecutionModeNativeAgent {
		floorCause = "native_agent"
	}
	if floor == 0 && floorCause != "" {
		log := a.logWith("", "").Debug
		if strings.HasPrefix(floorCause, "saved_summary_unreadable:") {
			log = a.logWith("", "").Warn
		}
		log("message: next-request estimate read full history", "module", "message", "receipt", true,
			"decision_point", "next_request_estimate", "conversation_id", conversation.ConversationID,
			"floor_generation", floor, "checkpoint_id", checkpointID, "cause", floorCause)
	}
	canonical, err := a.readHistoryAtFloor(ctx, id, mode, floor)
	if err != nil {
		return fail(seam.ContextEstimatePreparationUnavailable)
	}
	// The next request starts with the same initial loads the send path gives
	// it (newToolLoad), predicted from who sent the latest turn.
	producer := estimateProducerKind(canonical)
	defs = a.withJobsWorkerTools(defs, producer == seam.DAGRunWorkProducerKind)
	initiallyLoaded := ""
	if set := toolload.New(defs, initialToolLoads(producer, defs)...); set != nil {
		control := &seam.HostToolControl{Definitions: defs, Deferral: set.Deferral()}
		defs, _ = control.Advertised(false)
		initiallyLoaded = strings.Join(set.InitiallyLoaded(), ",")
	}
	if !estimateCoordinateMatches(canonical, conversation) {
		return fail(seam.ContextEstimateCoordinateChanged)
	}
	if mode == seam.ExecutionModeNativeAgent && nativeContextRetained(canonical) {
		a.logWith("", "").Debug("message: next-request estimate native context retained", "decision_point", "next_request_estimate", "conversation_id", id, "cause", seam.ContextEstimateNativeContextUnavailable)
		return fail(seam.ContextEstimateNativeContextUnavailable)
	}
	replay, _, _, _ := replayHistory(canonical)
	req := seam.DispatchRequest{Command: cmd, Binding: binding, AgentDefinition: definition, History: replay}
	// The estimate describes this target's next request, so the window it
	// counts the guide against reads this route's inventory, as preparation does.
	if target.RouteModel != nil {
		req.RouteModel = &seam.RouteModelCoordinate{RouteModelIntent: *target.RouteModel}
	}
	req.RequestSettings, err = seam.CaptureAcceptedModelRequestSettings(general, definition)
	if err != nil || req.RequestSettings == nil {
		return fail(seam.ContextEstimatePreparationUnavailable)
	}
	choice, err := a.readWindowChoice(ctx, seam.SurfaceEndpoint{}, conversation.ConversationID)
	if err != nil {
		return fail(seam.ContextEstimatePreparationUnavailable)
	}
	seam.ApplyWindowPolicy(req.RequestSettings, general, binding.AccountID, choice)
	// The request preparation sends is sized against one window, and the built-in
	// guide shrinks on a small one (withStandingWindow). Count the same window
	// here, or the meter counts a guide the next request will not carry.
	window, windowSource := a.estimateRequestWindow(ctx, req, conversation.ConversationID, target.WindowTokens)
	req = withStandingWindow(req, window)
	if err := a.nextRequestHostBlocks(ctx, revision, general, cmd, definition, canonical, &req); err != nil {
		return fail(seam.ContextEstimatePreparationUnavailable)
	}
	if !contextplan.HistoryFloorCovered(req.History, checkpoint) {
		return fail(seam.ContextEstimateCoordinateChanged)
	}
	projected, compatibility, err := contextplan.ProjectWithCompatibility(req, checkpoint)
	if err != nil {
		return fail(seam.ContextEstimatePreparationUnavailable)
	}
	checkpointCause := ""
	if checkpoint != nil && !compatibility.Usable() {
		checkpointCause = compatibility.Cause
		checkpoint = nil
	}
	confirmed, err := coordinates.ReadConversationCoordinate(ctx, conversation.ConversationID)
	if err != nil || confirmed != conversation {
		return fail(seam.ContextEstimateCoordinateChanged)
	}
	currentRevision, err := a.acceptanceRevision(ctx)
	if err != nil || currentRevision.String() != revision.String() {
		return fail(seam.ContextEstimateConfigurationChanged)
	}
	if a.contextEstimateActive(target.ConversationID) {
		return fail(seam.ContextEstimateActiveOperation)
	}
	if err := ctx.Err(); err != nil {
		return seam.ContextRequestEstimate{}, err
	}
	// The guide form this estimate counted, from the window attached above: the
	// same choice the adapter makes from the window preparation budgeted (an
	// observed smaller runner can still pick a shorter form there).
	_, guide := provider.StandingInstructionsForWindow(projected, provider.StandingGuideWindow(projected))
	catalog, body := seam.EstimateToolDefinitionTokens(defs), contextplan.Estimate(projected)
	tools := estimatedToolTokens(binding.RouteTypeID, mode, catalog, window)
	if counted != nil {
		*counted = startSize{tokens: body, catalog: catalog, request: projected}
	}
	out := seam.ContextRequestEstimate{InputTokens: body + tools, ToolTokens: tools, HistoryEntries: len(projected.History.Entries),
		Coordinate: conversation, ConfigRevision: revision, ExecutionMode: mode}
	if checkpoint != nil {
		out.CheckpointID = checkpoint.ID
	}
	a.logWith("", "").Debug("message: next-request estimate parts", "decision_point", "next_request_estimate",
		"conversation_id", conversation.ConversationID, "conversation_head_id", conversation.HeadID, "generation", conversation.Generation,
		"config_revision", revision.String(), "execution_mode", mode, "checkpoint_id", out.CheckpointID, "checkpoint_skip_cause", checkpointCause,
		"route_type_id", binding.RouteTypeID, "vendor_model_id", binding.VendorModelID,
		"host_tool_catalog_tokens", catalog, "host_tools_predicted_withheld", tools < catalog,
		"body_tokens", body, "tool_tokens", tools, "history_entries", out.HistoryEntries, "canonical_entries", len(canonical.Entries),
		"summary_bytes", len(projected.ContextSummary), "instructions_bytes", guide.StandingBytes,
		"keyframe_bytes", len(projected.Keyframe), "skills_index_bytes", len(projected.SkillsIndex),
		"window_tokens", window, "window_source", windowSource, "guide_window_tokens", guide.WindowTokens,
		"standing_guide_variant", guide.Variant, "standing_guide_cause", guide.Cause,
		"guide_bytes", guide.GuideBytes, "standing_tokens", guide.StandingTokens,
		"producer_kind", producer, "initially_loaded", initiallyLoaded)
	return out, nil
}

// estimateRequestWindow is the window this estimate counts the built-in
// operating guide against: the window preparation budgets the next request
// for (resolveContextPreparation), which is the selected target's measured
// window when the conversation has one, else the shared resolution order
// (route inventory, operator-configured bound, vendor documentation,
// Gormlin's default). It reads stored usage and the route inventory only: it
// makes no provider call, and an absent measurement never invents a provider
// window (LimitWindow still applies the operator's own bound). A window the
// caller already resolved for this target (pool member, Start list) is counted
// as given, so the meter's window and the counted guide are one number.
func (a *Authority) estimateRequestWindow(ctx context.Context, req seam.DispatchRequest, conversationID seam.OpaqueID, given int64) (int64, string) {
	var configured *int64
	full := false
	if req.RequestSettings != nil {
		configured, full = req.RequestSettings.ContextWindowTokens, req.RequestSettings.FullInputWindow
	}
	if given > 0 {
		return contextbudget.LimitWindow(given, configured), "caller_resolved"
	}
	if measured := a.contextMeasurement(ctx, conversationID, req.Binding, req.RouteModel); measured.WindowTokens != nil && *measured.WindowTokens > 0 {
		// The count's settings may differ from the target's. Reapply the same
		// window policy as dispatch before choosing the guide form.
		projected := contextbudget.ApplyContextBudget(measured, requestContextBudget(nil, req))
		window := contextbudget.LimitWindow(*projected.WindowTokens, configured)
		if a.log != nil && (window != *measured.WindowTokens || projected.WindowSource != measured.WindowSource) {
			a.logWith("", "").Debug("message: next-request window projected", "decision_point", "next_request_estimate",
				"conversation_id", conversationID, "model_id", req.Binding.VendorModelID,
				"measured_window_tokens", *measured.WindowTokens, "measured_window_source", measured.WindowSource,
				"window_tokens", window, "window_source", projected.WindowSource, "full_input_window", full)
		}
		return window, projected.WindowSource
	}
	resolved, _ := a.preparationWindow(ctx, req, configured, full)
	return contextbudget.LimitWindow(resolved.Tokens, configured), resolved.Source
}

// estimateProducerKind is the work producer of the latest turn, the best
// available prediction of who sends the next one. Empty when the latest turn
// was not produced by work or its origin was not retained.
func estimateProducerKind(canonical seam.Transcript) string {
	if n := len(canonical.Entries); n > 0 && canonical.Entries[n-1].Provenance != nil {
		return canonical.Entries[n-1].Provenance.ProducerKind
	}
	return ""
}
