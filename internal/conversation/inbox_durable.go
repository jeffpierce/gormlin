package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The transcript retains each queue's latest input and its delivery evidence.
// Replay eligibility is versioned because legacy claims could precede their
// durable record. A settle line retires the input, while a review line keeps
// its content visible without giving it to another turn.
const (
	factInboxQueue  = "inbox_queue"
	inboxLineQueue  = "queued"
	inboxLineSettle = "settled"
	inboxLineReview = "review"
)

// inboxQueueLine is the value of one inbox_queue fact. A later queued line for
// the same item (an edit) replaces the earlier content.
type inboxQueueLine struct {
	Op         string                     `json:"op"`
	ItemID     seam.OpaqueID              `json:"item_id"`
	Cause      string                     `json:"cause,omitempty"`
	Item       *seam.InboxItem            `json:"item,omitempty"`
	Send       *seam.SendCommand          `json:"send,omitempty"`
	Replay     *inboxReplay               `json:"replay_v1,omitempty"`
	Credential seam.CredentialReferenceID `json:"expected_credential_reference,omitempty"`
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
