package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type copiedModelChoice struct {
	revision int64
}

// copyModelChoice copies only a parent-owned saved selection as a fact line
// of the child. A projected default or last-used route remains governed by the
// child's current host precedence. The saved effort and revision stay exact.
func copyModelChoice(ctx context.Context, parent, child seam.OpaqueID) (*copiedModelChoice, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	saved, found, err := loadConversationChoice(ctx, parent)
	if err != nil || !found {
		return nil, err
	}
	release, err := acquireChoiceTransaction(ctx, child)
	if err != nil {
		return nil, err
	}
	defer release()
	if _, exists, err := loadConversationChoiceLocked(ctx, child); err != nil {
		return nil, err
	} else if exists {
		return nil, nil // a child choice published concurrently wins
	}
	if err := storeConversationChoiceLocked(ctx, child, saved); err != nil {
		return nil, err
	}
	return &copiedModelChoice{revision: saved.revision}, nil
}
