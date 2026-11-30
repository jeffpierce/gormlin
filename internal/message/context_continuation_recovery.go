package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A controlled compaction whose own closeout failed, or whose process died
// before it committed, is finished by a recovery pass. That pass used to
// commit the rollover and stop there: the chat stayed idle with no turn and
// no receipt at all, which is the symptom gormlin_bugs:427 names. The
// recovery pass now makes the same decision the operation's own closeout
// makes.

// ContinueRecoveredCompactions applies the continuation decision to the
// rollovers a recovery pass committed. Every in-place, non-slash compaction
// gets the same decision the operation's own closeout would have made, so a
// recovered compaction leaves the chat with its turn instead of silence.
func (a *Authority) ContinueRecoveredCompactions(ctx context.Context, results []seam.ContextRollover) {
	for _, result := range results {
		if result.Successor != nil {
			// A successor conversation is a work invocation's own handoff: its
			// work executor continues it, not this chat.
			continue
		}
		if result.Phase != "committed" {
			continue
		}
		a.decideCompactionContinuation(ctx, nil, "", result)
	}
}
