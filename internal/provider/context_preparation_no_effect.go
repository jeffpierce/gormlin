package provider

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func contextPreparationNoEffectInstructions(req seam.DispatchRequest) string {
	f := req.ContextPreparationNoEffect
	if req.Purpose != "" || f == nil || f.ObservedAt.IsZero() {
		return ""
	}
	target := f.Target
	if target.ConversationID == "" || target.OperationID == "" ||
		target.ConversationID != req.Command.ConversationID || target.OperationID != req.Command.OperationID ||
		target.HeadID != req.Command.ConversationHeadID || target.Generation != req.Command.ExpectedConversationGeneration {
		return ""
	}
	revision := uint64(0)
	if req.WorkingTurns != nil {
		revision = req.WorkingTurns.Revision
	}
	if target.WorkingRevision != revision {
		return ""
	}
	trigger := "automatic"
	if f.Manual {
		trigger = "manual"
	}
	return fmt.Sprintf("GORMLIN_HOST_CONTEXT_PREPARATION_NO_EFFECT: At %s the host planned %s summary preparation for conversation %s, operation %s, accepted transcript generation %d, working revision %d. The plan had no eligible source. The host did not send a summary-preparation model request or save a new checkpoint for this attempt. Any checkpoint described separately remains its own recorded result; it is not a new result of this attempt. Report this observed no-effect outcome for the preparation request and continue any remaining user work. This does not establish context reduction or semantic retention. A later independently required preparation remains available.",
		f.ObservedAt.UTC().Format(time.RFC3339Nano), trigger, target.ConversationID, target.OperationID, target.Generation, target.WorkingRevision)
}
