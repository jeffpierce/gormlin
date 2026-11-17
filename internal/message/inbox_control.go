package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) controlInboxSteer(ctx context.Context, store seam.InboxControlStore, req seam.LiveControlBegin) (seam.LiveControlCommand, error) {
	if command, delivered := a.steerNow(ctx, req); delivered {
		return command, nil
	}
	submitted, err := store.SubmitInboxControl(ctx, req)
	if err != nil {
		return submitted.Command, err
	}
	a.rememberInboxOwner(submitted.Owner)
	if req.Mode == "forceful" && submitted.Interrupt {
		if _, err = a.Cancel(ctx, req.Target.OperationID); err != nil {
			return submitted.Command, err
		}
	}
	a.scheduleInbox(submitted.Item.ConversationID)
	return submitted.Command, nil
}
