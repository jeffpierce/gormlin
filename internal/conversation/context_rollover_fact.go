package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// factRollover is written on a committed rollover's successor transcript. It
// is the one durable copy of the predecessor-to-successor link, the bootstrap
// the successor was seeded with and the Palace references. It is the first
// line of the successor's file: nothing of the successor exists on disk before
// the rollover is a transcript fact. Rollovers that
// have not committed end with the process; a committed one is rebuilt from
// this fact at boot.
const factRollover = "rollover"

type rolloverFact struct {
	View  seam.ContextRollover      `json:"view"`
	Start seam.ContextRolloverStart `json:"start"`
	// Title and TitleSource are the successor's meta, so boot can finish a
	// successor whose own facts did not land after this fact.
	Title       string `json:"title,omitempty"`
	TitleSource string `json:"title_source,omitempty"`
	// Store the successor's permission ceiling with the handoff, before
	// setup or archival can separate it from its predecessor.
	Authority *rolloverAuthority `json:"authority,omitempty"`
}

type rolloverAuthority struct {
	Child *conversationChildAuthority `json:"child,omitempty"`
}

// rebuildCommittedRollovers refills the context hub's rollover books from the
// rollover facts of the transcripts in files, logging one receipt line. Every
// recorded link is published; a successor whose own setup steps did not all
// land is finished first, and a failure to finish one is logged with the link
// kept.
func (s *Store) rebuildCommittedRollovers(ctx context.Context, files *TranscriptFiles) error {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	hub.action.Lock()
	defer hub.action.Unlock()
	started := time.Now()
	retained, scanned, err := readRetainedRollovers(ctx, files)
	if err != nil {
		return err
	}
	defer func() { files.notePass("rollovers", started, scanned) }()
	unsettled, opened := 0, 0
	for _, entry := range retained.facts {
		if entry.archived || entry.fact.Title == "" {
			continue
		}
		// A successor whose summary states every setup step is complete:
		// settling it would write nothing, so its transcript is not opened.
		if head, stated := retained.successorStated(ctx, entry.fact); stated {
			noteRolloverSetupPresent(entry.fact, *head)
			continue
		}
		opened++
		successorID := string(entry.fact.View.Successor.ConversationID)
		if files.openState(successorID) == nil {
			path, _, pathErr := files.path(successorID)
			bytes := int64(0)
			if pathErr == nil {
				bytes = transcriptFileBytes(path)
			}
			s.log.Info("conversation rollover boot pass needs successor state", "module", "conversation",
				"conversation_id", successorID, "command_id", entry.fact.View.CommandID,
				"reason", "the successor's summary leaves a setup step out; settlement writes only what it lacks",
				"transcript_bytes", bytes)
		}
		files.noteOpened(string(entry.fact.View.Successor.ConversationID), "rollover_successor")
		if err := s.settleRetainedRollover(ctx, files, entry.fact); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			unsettled++
			v := entry.fact.View
			s.log.Warn("conversation.context_rollover.successor_not_settled", "module", "conversation", "command_id", v.CommandID,
				"predecessor_conversation_id", v.Predecessor.ConversationID, "successor_conversation_id", v.Successor.ConversationID,
				"cause", err.Error(), "effect", "the link is kept; the successor's missing setup steps are not written this start")
		}
	}
	rebuilt := retained.publish()
	s.log.Info("conversation.context_rollover.rebuilt", "module", "conversation", "committed_rollovers", rebuilt,
		"records_found", len(retained.facts), "records_unread", retained.unread, "successors_not_settled", unsettled,
		"transcripts_known", scanned, "successors_opened", opened)
	return nil
}

// settleRetainedRollover finishes a successor whose setup steps did not all
// land, in the same action-then-lease order as a live commit, so its writes
// stay ordered with both conversations' other lifecycle owners.
func (s *Store) settleRetainedRollover(ctx context.Context, files *TranscriptFiles, fact rolloverFact) error {
	v := fact.View
	lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(v.Predecessor.ConversationID), string(v.Successor.ConversationID))
	if err != nil {
		return fmt.Errorf("hold rollover conversations: %w", err)
	}
	defer lease.Release()
	return s.settleRolloverSuccessor(ctx, files, fact)
}
