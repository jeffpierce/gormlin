package message

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var imageNoticeQueueMu sync.Mutex

// QueueImagePresentationNotice stores one host-authored inbox item per
// conversation, object and cause. Its deterministic item ID makes retries
// after restart replay the same durable inbox record.
func (a *Authority) QueueImagePresentationNotice(ctx context.Context, coord seam.AttachmentCoordinate,
	text, digest, cause string) (string, error) {
	a.imageNoticeMu.Lock()
	defer a.imageNoticeMu.Unlock()
	store, ok := a.store.(seam.InboxStore)
	if !ok {
		return "", errors.New("conversation inbox is unavailable")
	}
	return QueueImagePresentationNotice(ctx, store, coord, text, digest, cause)
}

// QueueImagePresentationNotice stores a host-authored item without waking an
// idle agent. A later real inbox submission batches it into that conversation's
// next turn. The deterministic identity also makes post-restart repeats safe.
func QueueImagePresentationNotice(ctx context.Context, store seam.InboxStore, coord seam.AttachmentCoordinate,
	text, digest, cause string) (string, error) {
	imageNoticeQueueMu.Lock()
	defer imageNoticeQueueMu.Unlock()
	key := sha256.Sum256([]byte(string(coord.ConversationID) + "\x00" + digest + "\x00" + cause))
	itemID := seam.OpaqueID("image-notice:" + hex.EncodeToString(key[:]))
	if store == nil {
		return "", errors.New("conversation inbox is unavailable")
	}
	items, err := store.ListInbox(ctx, coord)
	if err != nil {
		return "", err
	}
	for _, item := range items {
		if item.ItemID == itemID {
			return "already", nil
		}
	}
	_, err = store.SubmitInbox(ctx, seam.InboxSubmit{
		AttachmentCoordinate: coord,
		ItemID:               itemID,
		Content:              seam.TextContent(text), Mode: "accumulate", ExactTarget: true, HostAuthored: true,
	})
	if err != nil {
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.UnderlyingCause.Type == "inbox_item_identity_conflict" {
			return "already", nil
		}
	}
	if err != nil {
		return "", err
	}
	return "queued", nil
}
