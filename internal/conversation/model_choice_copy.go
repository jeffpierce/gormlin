package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type copiedModelChoice struct {
	revision int64
}

// copyModelChoiceTx copies only a parent-owned saved selection as a fact line
// of the child. A projected default or last-used route remains governed by the
// child's current host precedence. The saved effort and revision stay exact.
func copyModelChoiceTx(ctx context.Context, _ *ledger.WriteTx, parent, child seam.OpaqueID) (*copiedModelChoice, error) {
	saved, found, err := loadConversationChoice(ctx, parent)
	if err != nil || !found {
		return nil, err
	}
	if err := storeConversationChoice(ctx, child, saved); err != nil {
		return nil, err
	}
	return &copiedModelChoice{revision: saved.revision}, nil
}
