package conversation

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The ops of an inbox queue log line (inbox_queue_log.go): a queued line
// carries the item, a settle line retires it.
const (
	inboxLineQueue  = "queued"
	inboxLineSettle = "settled"
	// inboxDeliveryUnknown marks a queued line with no send command: there is
	// nothing to send it with, so boot puts it back failed, for review.
	inboxDeliveryUnknown = "host_interrupted_delivery_unknown"
)

// factInboxQueue is the fact earlier versions wrote each queue line under in
// the transcript itself. Nothing reads them as a queue any more, but
// transcripts still hold them, and a head read stops at one (opensTurnState).
const factInboxQueue = "inbox_queue"

// inboxQueueLine is one line of the inbox queue log. A later queued line for
// the same item (an edit, a rollover move) replaces the earlier content.
type inboxQueueLine struct {
	Op         string                     `json:"op"`
	ItemID     seam.OpaqueID              `json:"item_id"`
	Cause      string                     `json:"cause,omitempty"`
	Item       *seam.InboxItem            `json:"item,omitempty"`
	Send       *seam.SendCommand          `json:"send,omitempty"`
	Replay     *inboxReplay               `json:"replay_v1,omitempty"`
	Credential seam.CredentialReferenceID `json:"expected_credential_reference,omitempty"`
}
