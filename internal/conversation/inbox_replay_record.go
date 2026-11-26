package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A replay_v1 record is written by a host that gates every delivery on a
// durable claim. Legacy queue records carry no such guarantee.
var inboxReplayEpoch = seam.NewOpaqueID()

type inboxReplay struct {
	Epoch     seam.OpaqueID           `json:"queue_epoch"`
	Kind      string                  `json:"producer_kind"`
	Principal seam.OpaqueID           `json:"principal_id,omitempty"`
	Admission *seam.WakeAdmission     `json:"wake_admission,omitempty"`
	Command   *seam.WakeCreateCommand `json:"wake_command,omitempty"`
	// Goal and job owners qualify recovery against their own current source.
	SourceOwned bool `json:"source_owned,omitempty"`
}

func submissionReplay(pending *inboxSubmissionAttempt) *inboxReplay {
	kind := string(pending.item.Origin)
	if pending.control != nil {
		kind += ".steer"
	}
	return &inboxReplay{Epoch: inboxReplayEpoch, Kind: kind, Principal: pending.principal}
}

func replayQueueLine(item seam.InboxItem, replay *inboxReplay) inboxQueueLine {
	item.State = seam.InboxStatePending
	line := inboxQueueLine{Op: inboxLineQueue, ItemID: item.ItemID, Item: &item, Send: item.Send, Replay: replay}
	if item.Send != nil {
		line.Credential = item.Send.ExpectedCredentialReference
	}
	return line
}

// Reserve the identity while writing without holding the shared flight lock.
// The caller holds the conversation placement/visibility reservation and
// publishes the row immediately after this returns under the same flight lock.
func (s *Store) persistWakeInboxLocked(ctx context.Context, f *flightMemory, item *inboxRecord, wake seam.WakeAdmission, cmd seam.WakeCreateCommand, sourceOwned bool) error {
	if f.inboxSubmissions == nil {
		f.inboxSubmissions = make(map[seam.OpaqueID]*inboxSubmissionAttempt)
	}
	reservation := &inboxSubmissionAttempt{item: item.item, writing: true}
	f.inboxSubmissions[item.item.ItemID] = reservation
	item.item.ArrivalSequence = f.nextInboxSequence()
	item.replay = &inboxReplay{Epoch: inboxReplayEpoch, Kind: wake.Producer.Kind, Principal: wake.Producer.PrincipalID,
		Admission: &wake, Command: &cmd, SourceOwned: sourceOwned}
	defer delete(f.inboxSubmissions, item.item.ItemID)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		announceQuietChange()
	}()
	files, err := settledFiles(s.transcriptFiles)
	if err == nil {
		err = files.AppendFact(ctx, string(item.item.ConversationID), factInboxQueue, replayQueueLine(item.item, item.replay))
	}
	if err != nil {
		s.log.Warn("conversation.inbox.wake_queue_write_failed", "module", "conversation", "conversation_id", item.item.ConversationID,
			"item_id", item.item.ItemID, "producer_kind", wake.Producer.Kind, "cause", err.Error())
		return err
	}
	item.durable = true
	return nil
}
