package conversation

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// quietSignal wakes archive and delete waiters when something that writes into
// a conversation stops: a turn's dispatch ends or a child conversation finishes
// being created. Inbox and rollover changes arrive through the work-change
// signal. The channel is closed and replaced on each change, so a waiter takes
// it before checking and never misses one.
var quietSignal struct {
	mu sync.Mutex
	ch chan struct{}
}

func quietChanged() <-chan struct{} {
	quietSignal.mu.Lock()
	defer quietSignal.mu.Unlock()
	if quietSignal.ch == nil {
		quietSignal.ch = make(chan struct{})
	}
	return quietSignal.ch
}

func announceQuietChange() {
	quietSignal.mu.Lock()
	if quietSignal.ch != nil {
		close(quietSignal.ch)
		quietSignal.ch = nil
	}
	quietSignal.mu.Unlock()
}

// lineageWriting names what is writing into the conversation's work lineage
// right now, or "" when nothing is: a running turn, a message being queued or
// delivered, a context rollover settling, or the child conversation itself
// still being created. A queued message that is only waiting is not writing:
// its queue line travels with the transcript and comes back with it.
func (s *Store) lineageWriting(ctx context.Context, id seam.OpaqueID, lineage []seam.OpaqueID) (string, error) {
	owners := make(map[seam.OpaqueID]bool, len(lineage))
	for _, owner := range lineage {
		owners[owner] = true
		active, err := activeDispatchFor(ctx, owner)
		if err != nil {
			return "", fmt.Errorf("check running reply for %s: %w", owner, err)
		}
		if active {
			return "turn_running", nil
		}
	}
	if rolloverSettlementPending(lineage...) {
		return "rollover_settling", nil
	}
	if childCreationPending(s.homes, id) {
		return "child_creation", nil
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, pending := range f.inboxSubmissions {
		if owners[pending.item.ConversationID] {
			return "message_being_queued", nil
		}
	}
	for _, record := range f.inbox {
		if !owners[record.item.ConversationID] {
			continue
		}
		if wake := f.wakes[record.item.ItemID]; wake != nil && wake.stopping != nil && wake.stopping.busy {
			return "wake_withdrawal_recording", nil
		}
		if record.mutating {
			return "queued_message_changing", nil
		}
		if record.item.State == "preparing" {
			return "queued_message_delivering", nil
		}
	}
	return "", nil
}

// waitForQuietLineage holds an archive or delete until nothing is writing into
// the conversation's work lineage, and returns that lineage. Moving or removing
// the transcript while a turn, a message delivery, a rollover or a child's
// creation appends to it would split those lines from their conversation, so
// the action waits for them and then applies, in order. It wakes on the changes
// that end those writes, never on a clock; only the caller's cancellation ends
// the wait early.
func (s *Store) waitForQuietLineage(ctx context.Context, id seam.OpaqueID, action string) ([]seam.OpaqueID, error) {
	changed := make(chan struct{}, 1)
	stop := s.ObserveWorkChanges(func(WorkChange) {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	defer stop()
	started, waitingOn := time.Now(), ""
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		quiet := quietChanged()
		lineage, err := s.archiveWorkLineage(ctx, id)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			return nil, fmt.Errorf("check %s work lineage: %w", action, err)
		}
		cause, err := s.lineageWriting(ctx, id, lineage)
		if err != nil {
			return nil, err
		}
		if cause == "" {
			if waitingOn != "" {
				s.log.Info("conversation: "+action+" wait ended", "module", "conversation", "conversation_id", id,
					"lineage", len(lineage), "waited_ms", time.Since(started).Milliseconds(), "decision", "apply")
			}
			return lineage, nil
		}
		if cause != waitingOn {
			s.log.Info("conversation: "+action+" waits for the conversation's work", "module", "conversation", "receipt", true,
				"conversation_id", id, "lineage", len(lineage), "decision", "wait_then_apply", "cause", cause,
				"effect", "applies when this finishes")
			waitingOn = cause
		}
		select {
		case <-changed:
		case <-quiet:
		case <-ctx.Done():
			s.log.Info("conversation: "+action+" wait cancelled", "module", "conversation", "conversation_id", id,
				"cause", waitingOn, "waited_ms", time.Since(started).Milliseconds(), "error", ctx.Err().Error())
			return nil, ctx.Err()
		}
	}
}
