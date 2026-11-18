package codex

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// applyThreadSettings applies the turn's model and standing-agent
// instructions to a loaded thread. The installed app-server only accepts
// settings updates after an existing thread has been loaded by thread/resume.
// The resume developerInstructions field remains for servers that honor it
// directly; settings/update then applies or explicitly clears the persisted
// collaboration-mode overlay.
func (a *Adapter) applyThreadSettings(ctx context.Context, req seam.DispatchRequest, threadID, developerInstructions,
	definitionInstructions string) (*seam.TypedError, error) {
	settingsStarted := time.Now()
	_, err := a.transport.Do(ctx, methodThreadSettingsUpdate, map[string]any{
		"threadId": threadID,
		"collaborationMode": map[string]any{
			"mode": "default",
			"settings": map[string]any{
				"model":                  req.Binding.VendorModelID,
				"developer_instructions": developerInstructions,
			},
		},
	})
	logAttrs := []any{"method", methodThreadSettingsUpdate, "provider_thread_id", threadID,
		"config_revision", req.Command.ConfigRevision, "explicit_clear", definitionInstructions == "",
		"model", req.Binding.VendorModelID, "elapsed_ms", time.Since(settingsStarted).Milliseconds()}
	if req.AgentDefinition != nil {
		logAttrs = append(logAttrs, "standing_agent_id", req.AgentDefinition.StandingAgentID,
			"definition_revision", req.AgentDefinition.Revision, "agent_def_entry", req.AgentDefinition.AgentDefEntry)
	}
	log := a.log.With(seam.LogKeyModule, string(seam.ModuleProviderCodex),
		seam.LogKeyOperationID, string(req.Command.OperationID), seam.LogKeyTraceID, string(req.Command.TraceID))
	if err != nil {
		logAttrs = append(logAttrs, "status", "failed", "cause_type", "settings_update_failed", "effect", "standing-agent instructions not applied to this thread")
		log.Warn("codex: standing-agent instructions update failed", logAttrs...)
		if typed, ok := localMethodRefusal(err); ok {
			// This gate refusal happened before transport dispatch; do not
			// reclassify it as remote resume uncertainty.
			return &typed, nil
		}
		return nil, fmt.Errorf("codex: %s failed: %w", methodThreadSettingsUpdate, err)
	}
	logAttrs = append(logAttrs, "status", "applied")
	log.Info("codex: standing-agent instructions updated", logAttrs...)
	return nil, nil
}
