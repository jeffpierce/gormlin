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
// context (with the session bootstrap on a fresh conversation). Each part that
// cannot be read is left out and logged; the estimate never blocks on it.
func (a *Authority) nextRequestHostBlocks(ctx context.Context, revision seam.ConfigRevision, cmd seam.SendCommand,
	definition *seam.StandingAgentDefinition, transcript seam.Transcript, req *seam.DispatchRequest) {
	log := a.logWith("", "")
	settings := a.generalSettings
	if a.readGeneralSettings != nil {
		if read, err := a.readGeneralSettings(ctx); err == nil {
			settings = read
		} else {
			log.Debug("message: next-request estimate settings unavailable", "decision_point", "next_request_estimate", "cause_type", "settings_unavailable")
		}
	}
	tier, tierErr := seam.ResolvePermissionTier(settings.ConversationPermissionTiers[string(cmd.ConversationID)], "", settings.DefaultPermissionTier, revision)
	if tierErr == nil {
		req.PermissionTier = tier
	}
	workspaceRoot := ""
	if selection, err := admittedWorkspace(ctx, settings, a.workspaceRoot, a.workspaceReader, cmd.ConversationID); err == nil {
		workspaceRoot = selection.Path
	}
	if a.readSkillCatalog != nil {
		if catalog, err := a.readSkillCatalog(ctx, revision); err == nil {
			req.SkillsIndex = skillsIndex(catalog)
		}
	}
	req.Keyframe = formatHarnessKeyframe(time.Now(), transcript, seam.BindingCoordinate{}, "",
		seam.ContextWindowMeasurement{Reason: "no_request_observed"})
	text := a.automaticPalaceText(ctx, log, palaceTurn{configRevision: revision, workspaceRoot: workspaceRoot,
		cmd: cmd, definition: definition, fresh: len(transcript.Entries) == 0}, true)
	if text != "" {
		req.Keyframe += "\n\n" + text
	}
	log.Debug("message: next-request estimate host blocks", "decision_point", "next_request_estimate", "conversation_id", cmd.ConversationID,
		"config_revision", revision.String(), "keyframe_bytes", len(req.Keyframe), "palace_bytes", len(text),
		"skills_index_bytes", len(req.SkillsIndex), "permission_tier", string(tier.Tier))
}
