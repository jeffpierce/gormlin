package main

import (
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func anthropicCheckpointID(req seam.DispatchRequest) string {
	if req.ContextCheckpointFact != nil {
		return string(req.ContextCheckpointFact.ID)
	}
	return "none"
}

// Compare successive requests across accepted user turns in the same retained
// conversation segment. A different route/model or checkpoint has a separate
// baseline; operation identity is still logged on every actual request.
func anthropicManifestScope(req seam.DispatchRequest) string {
	if req.Command.ConversationID == "" {
		return string(req.Command.OperationID)
	}
	return fmt.Sprintf("conversation:%s/route:%s/model:%s/checkpoint:%s", req.Command.ConversationID,
		req.Binding.RouteInstanceID, req.Binding.VendorModelID, anthropicCheckpointID(req))
}

func logAnthropicFinalWireContext(log *slog.Logger, req seam.DispatchRequest, body []byte) {
	if !anthropicWireDebugEnabled(log) {
		return
	}
	facts := inspectAnthropicWireContext(req, body)
	prefixes := anthropicContentPrefixes(body)
	manifest := observeWireManifest(anthropicManifestScope(req), body, anthropicRequestSections(body))
	controls := inspectAnthropicGoalControlWire(req, body)
	controlText := seam.HostGoalControlPrompt(req.Command.OperationID, req.HostGoalControlEvents, false)
	host := provider.HostContextInstructions(req)
	related := provider.RelatedGoalContextInstructions(req.RelatedGoalContext)
	log.Debug("anthropic final wire host context", "module", "provider.anthropic",
		"operation_id", req.Command.OperationID, "trace_id", req.Command.TraceID,
		"conversation_id", req.Command.ConversationID, "conversation_generation", req.Command.ExpectedConversationGeneration,
		"checkpoint_id", anthropicCheckpointID(req), "manifest_scope", anthropicManifestScope(req),
		"config_revision", req.Command.ConfigRevision.String(), "purpose", req.Purpose,
		"account_id", req.Binding.AccountID, "route_instance_id", req.Binding.RouteInstanceID,
		"model_id", req.Binding.VendorModelID,
		"observation_scope", "codec_returned_json_before_http_credential_application",
		"wire_body_bytes", len(body), "wire_body_sha256", wireContextDigest(body),
		"wire_decode_status", facts.DecodeStatus,
		"goal_policy_bytes", len(req.GoalInstructions), "goal_policy_sha256", wireContextDigest([]byte(req.GoalInstructions)),
		"goal_policy_in_system", facts.GoalPolicyInSystem,
		"source_policy_bytes", len(req.SourceTrustInstructions), "source_policy_sha256", wireContextDigest([]byte(req.SourceTrustInstructions)),
		"source_policy_in_system", facts.SourcePolicyInSystem,
		"related_goal_context_count", len(req.RelatedGoalContext),
		"related_goal_context_bytes", len(related), "related_goal_context_sha256", wireContextDigest([]byte(related)),
		"related_goal_context_in_system", facts.RelatedGoalsInSystem,
		"host_context_bytes", len(host), "host_context_sha256", wireContextDigest([]byte(host)),
		"host_context_exact_system_block", facts.HostExactSystemBlock,
		"host_control_events", len(req.HostGoalControlEvents),
		"host_control_bytes", len(controlText), "host_control_sha256", wireContextDigest([]byte(controlText)),
		"host_control_exact_user_blocks", controls.CurrentExactBlocks,
		"host_control_outside_source_user_blocks", controls.CurrentOutsideBlocks,
		"historical_host_control_expected_blocks", controls.HistoryExpected,
		"historical_host_control_exact_user_blocks", controls.HistoryExactBlocks,
		"host_control_wire_locations", controls.Locations,
		"system_blocks", facts.SystemBlocks, "system_text_bytes", facts.SystemTextBytes,
		"system_block_fingerprints", facts.BlockFingerprints,
		"request_sections", manifest.Sections, "manifest_limit_reached", len(manifest.Sections) >= 96,
		"content_prefix_fingerprints", prefixes.Fingerprints, "content_section_count", prefixes.Count,
		"content_prefix_sha256", prefixes.FullSHA256, "content_prefix_limit_reached", prefixes.Truncated,
		"cache_points", manifest.CachePoints, "previous_cache_points", manifest.PreviousCachePoints,
		"cache_point_changes", manifest.CachePointChanges, "first_changed_section", manifest.FirstChange,
		"request_change_kind", manifest.ChangeKind)
}
