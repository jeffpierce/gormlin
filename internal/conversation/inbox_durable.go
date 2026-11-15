package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An item the operator queued (typed while a turn runs, or admitted from
// Discord) is written to its destination conversation's transcript when it is
// enqueued, so a crash before it commits does not lose it. The queue line is
// the only copy until the item is claimed: a committed user message that lists
// it in inbox_items (or a working-turn control link), or the admission line of
// the turn that claimed it, marks it consumed. A cancelled or withdrawn item
// writes a settle line. Job and child results are not written here; they
// re-derive their items from their own files.
const (
	factInboxQueue  = "inbox_queue"
	inboxLineQueue  = "queued"
	inboxLineSettle = "settled"
)

// inboxQueueLine is the value of one inbox_queue fact. A later queued line for
// the same item (an edit) replaces the earlier content.
type inboxQueueLine struct {
	Op     string            `json:"op"`
	ItemID seam.OpaqueID     `json:"item_id"`
	Cause  string            `json:"cause,omitempty"`
	Item   *seam.InboxItem   `json:"item,omitempty"`
	Send   *seam.SendCommand `json:"send,omitempty"`
}

// appendInboxQueued writes the item as pending on conversation.
func appendInboxQueued(conversation seam.OpaqueID, item seam.InboxItem) error {
	item.ConversationID, item.State = conversation, "pending"
	return appendDiscordFactLine(conversation, factInboxQueue, inboxQueueLine{Op: inboxLineQueue, ItemID: item.ItemID, Item: &item, Send: item.Send})
}

func appendInboxQueuedContext(ctx context.Context, files *TranscriptFiles, item seam.InboxItem) error {
	item.State = "pending"
	return files.AppendFact(ctx, string(item.ConversationID), factInboxQueue, inboxQueueLine{Op: inboxLineQueue, ItemID: item.ItemID, Item: &item, Send: item.Send})
}

func appendInboxSettledContext(ctx context.Context, files *TranscriptFiles, conversation, item seam.OpaqueID, cause string) error {
	return files.AppendFact(ctx, string(conversation), factInboxQueue, inboxQueueLine{Op: inboxLineSettle, ItemID: item, Cause: cause})
}

// appendInboxSettled writes that the item will not be delivered.
func appendInboxSettled(conversation, item seam.OpaqueID, cause string) error {
	return appendDiscordFactLine(conversation, factInboxQueue, inboxQueueLine{Op: inboxLineSettle, ItemID: item, Cause: cause})
}

// rehomeDurableInbox moves the durable copy of one item to a rollover
// successor: queued on the successor first, then settled on the predecessor.
func rehomeDurableInbox(from seam.OpaqueID, item seam.InboxItem) error {
	if err := appendInboxQueued(item.ConversationID, item); err != nil {
		return err
	}
	if err := appendInboxSettled(from, item.ItemID, "rolled_over"); err != nil {
		return fmt.Errorf("conversation: settle rehomed inbox item %s on %s: %w", item.ItemID, from, err)
	}
	return nil
}

// rehomeDurableInboxContext keeps rehome notifications in the caller's
// transaction scope, including a partially completed copy.
func rehomeDurableInboxContext(ctx context.Context, files *TranscriptFiles, from seam.OpaqueID, item seam.InboxItem) error {
	item.State = "pending"
	if err := files.AppendFact(ctx, string(item.ConversationID), factInboxQueue, inboxQueueLine{Op: inboxLineQueue, ItemID: item.ItemID, Item: &item, Send: item.Send}); err != nil {
		return err
	}
	if err := files.AppendFact(ctx, string(from), factInboxQueue, inboxQueueLine{Op: inboxLineSettle, ItemID: item.ItemID, Cause: "rolled_over"}); err != nil {
		return fmt.Errorf("conversation: settle rehomed inbox item %s on %s: %w", item.ItemID, from, err)
	}
	return nil
}
