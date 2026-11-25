package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// nextRequestHostBlocks fills the host-origin blocks the dispatch adds to a
// request beyond the instructions and transcript, so the estimate counts what
// the builder sends from the builder's own definitions: the permission-tier and
// skills-index host instructions, the keyframe stamp and the automatic Palace
// context (with the session bootstrap on a genuinely fresh canonical history).
// Required preparation reads fail explicitly rather than imply a complete count.
func (a *Authority) nextRequestHostBlocks(ctx context.Context, revision seam.ConfigRevision, settings seam.GeneralSettings, cmd seam.SendCommand,
	definition *seam.StandingAgentDefinition, transcript seam.Transcript, req *seam.DispatchRequest) error {
	log := a.logWith("", "")
	tier, tierErr := seam.ResolveConfiguredPermissionTier(settings, cmd.ConversationID, cmd.StandingAgentID, revision)
	if tierErr != nil {
		return tierErr
	}
	req.PermissionTier = tier
	selection, err := admittedWorkspace(ctx, settings, a.workspaceRoot, a.workspaceReader, cmd.ConversationID)
	if err != nil {
		return err
	}
	if a.readSkillCatalog != nil {
		catalog, err := a.readSkillCatalog(ctx, revision)
		if err != nil {
			return err
		}
		req.SkillsIndex = skillsIndex(catalog)
	}
	req.Keyframe = formatHarnessKeyframe(time.Now(), transcript, req.Binding, tier.Tier, "",
		seam.ContextWindowMeasurement{Reason: "no_request_observed"})
	text := a.automaticPalaceText(ctx, log, palaceTurn{configRevision: revision, workspaceRoot: selection.Path,
		cmd: cmd, definition: definition, fresh: len(transcript.Entries) == 0 && (transcript.Recovery == nil || transcript.Recovery.Previous == nil)}, true)
	if text != "" {
		req.Keyframe += "\n\n" + text
	}
	log.Debug("message: next-request estimate host blocks", "decision_point", "next_request_estimate", "conversation_id", cmd.ConversationID,
		"config_revision", revision.String(), "keyframe_bytes", len(req.Keyframe), "palace_bytes", len(text),
		"skills_index_bytes", len(req.SkillsIndex), "permission_tier", string(tier.Tier))
	return nil
}
