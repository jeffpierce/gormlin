package child

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
)

func verifyChildControlScope(ctx context.Context, guard conversation.ChildControlGuard) error {
	check, release, err := guard(ctx)
	if err != nil {
		return err
	}
	defer release()
	unlock, err := check()
	if err != nil {
		return err
	}
	defer unlock()
	return nil
}
