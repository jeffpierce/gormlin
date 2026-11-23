package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// notifyCatalogContext tells the sidebar the conversation list moved (a conversation was created, renamed,
// archived, deleted, pinned, muted, moved workspace, got a title or a new Main). Call it after the change and
// after hub.mu is released; inside a catalog action ctx defers it until that action's locks are released.
// The push carries no data: the page re-reads the catalog once (useConversationControllers.ts).
func notifyCatalogContext(ctx context.Context, revision int64) {
	notifyStateContext(ctx, seam.StateTopicConversationCatalog, seam.StateScopeGlobal, revision)
}
