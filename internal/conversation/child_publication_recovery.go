package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recoverChildPublication never replays activation intent after a restart.
// Exact parent evidence can prove consumption. Otherwise the bounded result
// is restored for operator review using the existing inbox UI, not executed.
func (s *Store) recoverChildPublication(ctx context.Context, producer *WorkProducer, st *childState, obs seam.ChildResultObservation, p childPublicationProgress) error {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	wake := p.Publication.Wake
	item, queued, retired, consumed, err := files.childPublicationInboxState(ctx, wake.Destination.ConversationID, wake.WorkOriginID)
	if err != nil {
		return err
	}
	if consumed {
		p.restarted = false
		st.mu.Lock()
		st.published[obs.ResultID] = p.Publication
		st.mu.Unlock()
		return s.finishChildPublicationProgress(ctx, st, p)
	}
	if !retired {
		// Own the identity before the review queue fact is written. Other
		// producers honor the same reservation while transcript I/O is open.
		f := s.flight()
		id := wake.WorkOriginID
		f.mu.Lock()
		if f.inboxSubmissions[id] != nil || f.rehomeAttempts[id] != nil {
			f.mu.Unlock()
			return inboxIdentityConflict()
		}
		if old := f.inbox[id]; old != nil {
			same := old.rehome == nil && old.claim == nil && p.Command.InboxChildResult != nil &&
				old.item.ConversationID == wake.Destination.ConversationID && old.item.Origin == "agent" &&
				old.item.SourceRef == p.Command.InboxSourceRef && reflect.DeepEqual(old.item.ChildResult, p.Command.InboxChildResult) &&
				reflect.DeepEqual(old.item.Content, p.Command.Input)
			f.mu.Unlock()
			if !same {
				return inboxIdentityConflict()
			}
			return childPublicationReviewError{}
		}
		if f.live[id] != nil || f.wakes[id] != nil {
			f.mu.Unlock()
			return inboxIdentityConflict()
		}
		reservation := &inboxSubmissionAttempt{item: seam.InboxItem{ItemID: id, ConversationID: wake.Destination.ConversationID}}
		if f.inboxSubmissions == nil {
			f.inboxSubmissions = make(map[seam.OpaqueID]*inboxSubmissionAttempt)
		}
		f.inboxSubmissions[id] = reservation
		f.mu.Unlock()
		hold := false
		defer func() {
			if hold {
				return
			}
			f.mu.Lock()
			if f.inboxSubmissions[id] == reservation {
				delete(f.inboxSubmissions, id)
			}
			f.mu.Unlock()
		}()
		if !queued {
			item = seam.InboxItem{ItemID: wake.WorkOriginID, ConversationID: wake.Destination.ConversationID,
				Origin: "agent", SourceRef: p.Command.InboxSourceRef, ChildResult: p.Command.InboxChildResult,
				Content: p.Command.Input, Revision: 1, CreatedAt: wake.CreatedAt}
			// This is a review copy of an interrupted publication, not a runnable
			// producer queue. Existing restore semantics always restore it failed.
			line := inboxQueueLine{Op: inboxLineQueue, ItemID: item.ItemID, Item: &item}
			if err := files.AppendFact(ctx, string(item.ConversationID), factInboxQueue, line); err != nil {
				confirmed, reconcileErr := reconcileTranscriptFact(context.WithoutCancel(ctx), string(item.ConversationID), factInboxQueue, line, err, files)
				if reconcileErr != nil {
					var attempted *TranscriptAppendError
					hold = errors.As(err, &attempted) && attempted.MayHaveWritten
					return reconcileErr
				}
				if !confirmed {
					return err
				}
			}
		}
		item.State, item.Cause = seam.InboxStateFailed, "host_interrupted_delivery_unknown"
		f.mu.Lock()
		if f.inboxSubmissions[id] != reservation || f.inbox[id] != nil || f.rehomeAttempts[id] != nil || f.live[id] != nil || f.wakes[id] != nil {
			hold = true
			f.mu.Unlock()
			return inboxIdentityConflict()
		}
		item.ArrivalSequence = f.nextInboxSequence()
		f.inbox[item.ItemID] = &inboxRecord{item: item, principal: producer.identity.PrincipalID, durable: true}
		f.mu.Unlock()
		notifyStateContext(ctx, seam.StateTopicConversationInbox, string(item.ConversationID), 0)
	}
	s.log.Warn("conversation.child.publication_delivery_unknown", "module", "conversation", "result_id", obs.ResultID,
		"work_origin_id", wake.WorkOriginID, "conversation_id", wake.Destination.ConversationID, "review_dismissed", retired,
		"effect", "parent delivery may have occurred; result retained for review without automatic wake")
	return childPublicationReviewError{}
}

// childPublicationInboxState shares the committed transcript boundary; a raw
// uncommitted body is never treated as proof of no effect or success.
func (f *TranscriptFiles) childPublicationInboxState(ctx context.Context, conversation, id seam.OpaqueID) (item seam.InboxItem, queued, retired, consumed bool, err error) {
	if err = ctx.Err(); err != nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(string(conversation))
	if err != nil {
		return item, false, false, false, err
	}
	projection, err := projectCommitted(string(conversation), state.ordered)
	if err != nil {
		return item, false, false, false, err
	}
	for _, line := range state.ordered {
		switch {
		case line.Kind == factKinds && line.Fact == factInboxQueue:
			var q inboxQueueLine
			if err := json.Unmarshal(line.Value, &q); err != nil {
				return item, false, false, false, fmt.Errorf("child publication inbox fact: %w", err)
			}
			if q.ItemID != id {
				continue
			}
			if q.Op == inboxLineSettle {
				retired = true
			}
			if q.Op == inboxLineQueue && q.Item != nil {
				item, queued = *q.Item, true
				item.Send = q.Send
			}
		case line.Kind == "admission":
			var accepted seam.Accepted
			if err := json.Unmarshal(line.Accepted, &accepted); err != nil {
				return item, false, false, false, err
			}
			for _, candidate := range accepted.InboxItems {
				if candidate.ItemID == id {
					item.OperationID = accepted.OperationID
				}
			}
		case line.Kind == "message" && line.Message != nil && projection.entries[line.EntryID]:
			for _, candidate := range line.Message.InboxItems {
				if candidate.ItemID == id {
					consumed = true
				}
			}
			if line.Message.WorkingTurns != nil {
				for _, turn := range line.Message.WorkingTurns.Turns {
					for _, link := range turn.ControlLinks {
						if link.InboxItemID == id {
							consumed = true
						}
					}
				}
			}
		}
	}
	return
}

type childPublicationReviewError struct{}

func (childPublicationReviewError) Error() string {
	return "The earlier parent wake may already have been consumed. The child result is retained for review without automatic redelivery; inspect the parent's inbox and history before sending it again."
}
func isChildPublicationReview(err error) bool {
	_, ok := err.(childPublicationReviewError)
	return ok
}

func (childPublicationReviewError) Unwrap() error {
	return seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseRouting,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
		Message:         childPublicationReviewError{}.Error(),
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "child_publication_delivery_unknown"}}
}
