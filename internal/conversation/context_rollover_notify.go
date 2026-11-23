package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// notifyRolloverCommitted tells the page that a rollover finished. The open tab
// follows its conversation to the successor only when the predecessor's context
// status reads phase "committed" with settling done (ContextStatusPanel.tsx), and
// that read runs on the predecessor's activity push. The commit's last step
// (settling off) writes no line to the predecessor's transcript: the handoff is
// the successor's first entry. So without this push the page's last read can be
// one taken mid-commit, and the tab stays on the old conversation
// (gormlin_bugs card 'compaction did not move the tab', Mon 2026-11-23 13:58 PT).
func notifyRolloverCommitted(ctx context.Context, view seam.ContextRollover) {
	notifyActivityContext(ctx, string(view.Predecessor.ConversationID))
	if view.Successor != nil {
		notifyActivityContext(ctx, string(view.Successor.ConversationID))
	}
}
