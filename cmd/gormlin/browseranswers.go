package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateBrowserAnswerReference(ctx context.Context, store *conversation.Store, endpoint seam.SurfaceEndpoint, ref seam.BrowserAnswerReference) error {
	if store == nil || ref.ConversationID == "" || ref.OperationID == "" {
		return fmt.Errorf("browser answer authority unavailable")
	}
	return nil
}

func (b *browserWiring) recordAnswerReference(ctx context.Context, cmd bridge.BrowserControlEvent) error {
	if cmd.AnswerID == "" {
		return fmt.Errorf("answer id is required")
	}
	if strings.TrimSpace(cmd.AnswerState) == "" {
		cmd.AnswerState = "queued"
	}
	now := time.Now().UTC()
	candidate := seam.BrowserAnswerReference{ID: cmd.AnswerID, TabID: cmd.TabID, ConversationID: cmd.ConversationID,
		RequestID: cmd.RequestID, OperationID: cmd.OperationID, ObservedURL: cmd.ObservedURL, State: cmd.AnswerState,
		CreatedAt: now, UpdatedAt: now}
	if b.answerValidator != nil {
		if err := b.answerValidator(ctx, cmd.Endpoint, candidate); err != nil {
			return err
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.admitOrdinaryMutationLocked(ctx); err != nil {
		return err
	}
	if _, closed := b.closedAnswers[cmd.AnswerID]; closed {
		return fmt.Errorf("answer reference is closed")
	}
	var source *browserTabState
	for _, tab := range b.tabs {
		if tab.ID == cmd.TabID {
			source = tab
			break
		}
	}
	if source == nil {
		for i := range b.closedTabs {
			if b.closedTabs[i].ID == cmd.TabID {
				source = &b.closedTabs[i]
				break
			}
		}
	}
	if source == nil {
		return fmt.Errorf("answer source tab not found")
	}
	if b.refusePrivateStore("browser_answer", source) {
		return fmt.Errorf("an answer from a private tab can't be saved as a browser reference")
	}
	if b.refuseSecureStore(ctx, "browser_answer", source) {
		return fmt.Errorf("%s: an answer from a secure tab can't be saved", causeSecureStoreRefused)
	}
	for i := range b.answers {
		answer := &b.answers[i]
		if answer.ID == cmd.AnswerID || answer.RequestID == cmd.RequestID {
			if answer.ID != cmd.AnswerID || answer.RequestID != cmd.RequestID || answer.TabID != cmd.TabID || answer.ConversationID != cmd.ConversationID || answer.OperationID != cmd.OperationID || answer.ObservedURL != cmd.ObservedURL {
				return fmt.Errorf("answer reference identity conflict")
			}
			answer.ObservedURL, answer.State, answer.UpdatedAt = cmd.ObservedURL, cmd.AnswerState, now
			return nil
		}
	}
	b.answers = append(b.answers, seam.BrowserAnswerReference{
		ID: cmd.AnswerID, TabID: cmd.TabID, ConversationID: cmd.ConversationID,
		RequestID: cmd.RequestID, OperationID: cmd.OperationID, ObservedURL: cmd.ObservedURL,
		State: cmd.AnswerState, CreatedAt: now, UpdatedAt: now,
	})
	return nil
}

func (b *browserWiring) closeAnswerReference(answerID string) error {
	return b.closeAnswerReferenceContext(context.Background(), answerID)
}
func (b *browserWiring) closeAnswerReferenceContext(ctx context.Context, answerID string) error {
	if answerID == "" {
		return fmt.Errorf("answer id is required")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.admitOrdinaryMutationLocked(ctx); err != nil {
		return err
	}
	if b.closedAnswers == nil {
		b.closedAnswers = make(map[string]struct{})
	}
	b.closedAnswers[answerID] = struct{}{}
	for i, answer := range b.answers {
		if answer.ID == answerID {
			b.answers = append(b.answers[:i], b.answers[i+1:]...)
			return nil
		}
	}
	return nil
}

func (b *browserWiring) persistAnswerChange() error {
	if err := b.saveLibrary(); err != nil {
		return err
	}
	b.postState()
	return nil
}
