package conversation

import (
	"context"
	"errors"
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
}

// rebuildCommittedRollovers refills the context hub's rollover books from the
// rollover facts of the transcripts in files, logging one receipt line.
func (s *Store) rebuildCommittedRollovers(ctx context.Context, files *TranscriptFiles) error {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	hub.action.Lock()
	defer hub.action.Unlock()
	started := time.Now()
	retained, scanned, err := readRetainedRollovers(ctx, files)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		retained.unknown = errors.Join(retained.unknown, err)
	}
	defer func() { files.notePass("rollovers", started, scanned) }()
	for _, entry := range retained.facts {
		if retained.unknown != nil {
			break
		}
		v := entry.fact.View
		if retained.issues[v.Predecessor.ConversationID] != nil || retained.issues[v.Successor.ConversationID] != nil {
			continue
		}
		if err := retained.checkLiveEntry(entry); err != nil {
			retained.issue(err, v.Predecessor.ConversationID, v.Successor.ConversationID)
			continue
		}
		if err := retained.validateCoordinate(ctx, v.CommandID, v.Predecessor); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			retained.issue(err, v.Predecessor.ConversationID, v.Successor.ConversationID)
			continue
		}
		if err := validateRolloverSuccessorSetup(ctx, retained.views[v.Successor.ConversationID], entry.fact); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			retained.issue(err, v.Predecessor.ConversationID, v.Successor.ConversationID)
			continue
		}
		if !entry.archived && entry.fact.Title != "" {
			// Rebuilding may finish missing successor facts just like a live
			// commit. Keep those writes ordered with both conversations' other
			// lifecycle owners, in the same action-then-lease order as commit.
			lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(v.Predecessor.ConversationID), string(v.Successor.ConversationID))
			if err == nil {
				err = func() error {
					defer lease.Release()
					return s.settleRolloverSuccessor(ctx, files, entry.fact)
				}()
			}
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				retained.issue(err, v.Predecessor.ConversationID, v.Successor.ConversationID)
				continue
			}
		}
		if err := retained.validateCoordinate(ctx, v.CommandID, *v.Successor); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			retained.issue(err, v.Predecessor.ConversationID, v.Successor.ConversationID)
		}
	}
	retained.propagatePredecessorIssues()
	rebuilt := retained.publish()
	s.log.Info("conversation.context_rollover.rebuilt", "module", "conversation", "committed_rollovers", rebuilt, "affected_conversations", len(retained.issues), "unknown_evidence", retained.unknown != nil)
	return nil
}
