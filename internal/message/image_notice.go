package message

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// QueueImagePresentationNotice stores one host-authored inbox item per
// conversation, object and cause. Its deterministic item ID makes retries
// after restart replay the same durable inbox record.
func (a *Authority) QueueImagePresentationNotice(ctx context.Context, coord seam.AttachmentCoordinate,
	text, digest, cause string) (bool, error) {
	a.imageNoticeMu.Lock()
	defer a.imageNoticeMu.Unlock()
	key := sha256.Sum256([]byte(string(coord.ConversationID) + "\x00" + digest + "\x00" + cause))
	itemID := seam.OpaqueID("image-notice:" + hex.EncodeToString(key[:]))
	store, ok := a.store.(seam.InboxStore)
	if !ok {
		return false, errors.New("conversation inbox is unavailable")
	}
	items, err := store.ListInbox(ctx, coord)
	if err != nil {
		return false, err
	}
	for _, item := range items {
		if item.ItemID == itemID {
			return false, nil
		}
	}
	_, err = a.SubmitInbox(ctx, seam.InboxSubmit{
		AttachmentCoordinate: coord,
		ItemID:               itemID,
		Content:              seam.TextContent(text), Mode: "accumulate", ExactTarget: true, HostAuthored: true,
	})
	return err == nil, err
}
