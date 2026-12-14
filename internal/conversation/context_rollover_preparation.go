package conversation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PreparePendingContextRollovers retries preparation before the background
// coordinator lists actionable rollovers or performs any Palace handoff.
func (s *Store) PreparePendingContextRollovers(ctx context.Context) error {
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	hub.mu.Lock()
	var pending []seam.OpaqueID
	for _, id := range hub.rolloverOrder {
		if record := hub.rollovers[id]; record != nil && record.preparing {
			pending = append(pending, id)
		}
	}
	hub.mu.Unlock()
	var failures []error
	for _, id := range pending {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		err := func() error {
			hub.action.Lock()
			defer hub.action.Unlock()
			return s.prepareContextRollover(ctx, id)
		}()
		if err != nil {
			failures = append(failures, fmt.Errorf("rollover %s: %w", id, err))
		}
	}
	return errors.Join(failures...)
}

// prepareContextRollover requires hub.action, but does not hold hub.mu while
// the child job is written. The retained start is the retry authority.
func (s *Store) prepareContextRollover(ctx context.Context, id seam.OpaqueID) error {
	if err := s.lockChildCloseout(ctx, "rollover_prepare", "command_id", safeLogID(id)); err != nil {
		return err
	}
	defer childCloseoutMu.Unlock()
	hub.mu.Lock()
	record := hub.rollovers[id]
	if record == nil || !record.preparing {
		hub.mu.Unlock()
		return nil
	}
	source := record.start.SourceOperationID
	hub.mu.Unlock()
	return s.finishRolloverPreparation(ctx, id, source)
}

// finishRolloverPreparation requires both hub.action and childCloseoutMu.
func (s *Store) finishRolloverPreparation(ctx context.Context, id, source seam.OpaqueID) error {
	err := s.markCloseoutRollover(ctx, source, id)
	var causeChanged bool
	var predecessor string
	hub.mu.Lock()
	if record := hub.rollovers[id]; record != nil && record.preparing {
		before := record.view.Cause
		if err == nil {
			record.preparing = false
			record.view.Cause = ""
		} else {
			record.view.Cause = "Child result closeout could not be saved; retrying."
		}
		record.view.UpdatedAt = time.Now().UTC()
		causeChanged, predecessor = record.view.Cause != before, string(record.view.Predecessor.ConversationID)
	}
	hub.mu.Unlock()
	if causeChanged {
		// The old tab shows this cause from its context status read, which runs on the predecessor's activity push.
		notifyActivityContext(ctx, predecessor)
	}
	if err != nil {
		s.log.Error("conversation.context_rollover.closeout_prepare_failed", "module", "conversation", "command_id", id, "source_operation_id", source, "cause", err.Error(), "effect", "rollover preparation will be retried")
		return fmt.Errorf("prepare child result closeout: %w", err)
	}
	return nil
}
