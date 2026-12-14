package conversation

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The ops of an inbox queue log line (inbox_queue_log.go): a queued line
// carries the item, a settle line retires it.
const (
	inboxLineQueue  = "queued"
	inboxLineSettle = "settled"
)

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
	// Legacy marks a message the upgrade import carried over from a transcript
	// (inbox_queue_legacy.go): it is put back only once the import finished.
	Legacy bool `json:"legacy,omitempty"`
}
