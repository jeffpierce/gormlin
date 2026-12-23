package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboxReplay is what a restart needs besides the item to queue it again: who
// produced it and, for a wake, its admission and command.
type inboxReplay struct {
	Job       *queuedJobResult        `json:"job_result,omitempty"`
	Discord   *discordEventLine       `json:"discord_event,omitempty"`
	Kind      string                  `json:"producer_kind"`
	Principal seam.OpaqueID           `json:"principal_id,omitempty"`
	Admission *seam.WakeAdmission     `json:"wake_admission,omitempty"`
	Command   *seam.WakeCreateCommand `json:"wake_command,omitempty"`
	// Merge and goal owners restore their own wakes, so the inbox queue log
	// holds no line for them.
	SourceOwned bool `json:"source_owned,omitempty"`
	// TaskOriginID is the Jobs worker a steer was sent to.
	TaskOriginID seam.OpaqueID `json:"task_origin_id,omitempty"`
}

// A release can reach settings before its settle line reaches the queue.
// Ask the owner outside flight.mu; only a confirmed release retires the item.
func (s *Store) scheduleWithdrawn(line inboxQueueLine) bool {
	r := line.Replay
	if s.scheduleRelease == nil || r == nil || r.Admission == nil || r.Admission.Producer.Kind != "heartbeat.occurrence" {
		return false
	}
	occurrence := r.Admission.Producer.ResourceID
	schedule, released, err := s.scheduleRelease(occurrence)
	if err != nil {
		s.log.Warn("conversation.inbox.schedule_read_failed", "module", "conversation", "occurrence_id", occurrence, "item_id", line.ItemID,
			"cause", err.Error(), "effect", "the message follows normal inbox restore")
		return false
	}
	if released {
		s.log.Info("conversation.inbox.schedule_withdrawn", "module", "conversation", "receipt", true, "schedule_id", schedule,
			"occurrence_id", occurrence, "item_id", line.ItemID, "cause", "source_withdrawn")
	}
	return released
}

func submissionReplay(pending *inboxSubmissionAttempt) *inboxReplay {
	replay := &inboxReplay{Kind: string(pending.item.Origin), Principal: pending.principal}
	if pending.control != nil {
		replay.Kind += ".steer"
		replay.TaskOriginID = taskOriginOf(pending.control.command.Target.Origin)
	}
	return replay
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
	if item.replay == nil {
		item.replay = &inboxReplay{}
	}
	item.replay.Kind, item.replay.Principal = wake.Producer.Kind, wake.Producer.PrincipalID
	item.replay.Admission, item.replay.Command, item.replay.SourceOwned = &wake, &cmd, sourceOwned
	defer delete(f.inboxSubmissions, item.item.ItemID)
	if sourceOwned {
		return nil
	}
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		announceQuietChange()
	}()
	q, err := s.inboxQueue()
	if err == nil {
		err = q.queued(replayQueueLine(item.item, item.replay))
	}
	if err != nil {
		s.log.Warn("conversation.inbox.wake_queue_write_failed", "module", "conversation", "conversation_id", item.item.ConversationID,
			"item_id", item.item.ItemID, "producer_kind", wake.Producer.Kind, "cause", err.Error())
		return err
	}
	item.durable = true
	if item.replay.Job != nil {
		if err := s.enrollInboxResult(context.WithoutCancel(ctx), item.replay); err != nil {
			// Return the durable line to the ordinary restore pass. Until the job
			// save succeeds this item is never exposed to a provider.
			f.restoreMu.Lock()
			q.mu.Lock()
			q.replay = append(q.replay, replayQueueLine(item.item, item.replay))
			q.mu.Unlock()
			f.mu.Lock()
			f.restored = false
			f.mu.Unlock()
			f.restoreMu.Unlock()
			return &seam.JobResultRetentionError{Err: err}
		}
	}
	return nil
}
