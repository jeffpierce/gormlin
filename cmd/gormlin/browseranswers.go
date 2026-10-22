package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateBrowserAnswerReference(ctx context.Context, db *ledger.Ledger, endpoint seam.SurfaceEndpoint, ref seam.BrowserAnswerReference) error {
	if db == nil || endpoint.EndpointID == "" || endpoint.Generation <= 0 || endpoint.PrincipalID == "" {
		return fmt.Errorf("browser answer authority unavailable")
	}
	tx, err := db.BeginRead(ctx)
	if err != nil {
		return err
	}
	defer tx.Close()
	var attached int
	err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM conversation_attachments a JOIN surface_endpoints e ON e.endpoint_id=a.endpoint_id AND e.endpoint_generation=a.endpoint_generation WHERE a.endpoint_id=? AND a.endpoint_generation=? AND a.conversation_id=? AND a.closed=0 AND e.principal_id=? AND e.host_id=? AND e.closed=0`, string(endpoint.EndpointID), endpoint.Generation, ref.ConversationID, string(endpoint.PrincipalID), string(endpoint.HostID)).Scan(&attached)
	if err != nil || attached != 1 {
		return fmt.Errorf("answer conversation is not attached to this principal")
	}
	var operationConversation, operationState string
	var messageID sql.NullString
	err = tx.QueryRow(ctx, `SELECT conversation_id,state,message_id FROM operations WHERE operation_id=?`, ref.OperationID).Scan(&operationConversation, &operationState, &messageID)
	if errors.Is(err, sql.ErrNoRows) {
		dispatch, found, dispatchErr := conversation.ReadBrowserAnswerDispatch(ctx, tx, seam.OpaqueID(ref.OperationID))
		if dispatchErr != nil {
			return dispatchErr
		}
		if !found {
			return fmt.Errorf("answer operation is not host-admitted")
		}
		if string(dispatch.Accepted.ConversationID) != ref.ConversationID {
			return fmt.Errorf("answer operation conversation mismatch")
		}
		if ref.State == "completed" {
			return fmt.Errorf("completed answer lacks retained operation message")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if operationConversation != ref.ConversationID {
		return fmt.Errorf("answer operation conversation mismatch")
	}
	if ref.State == "completed" || operationState == "completed" {
		if operationState != "completed" || !messageID.Valid || messageID.String == "" {
			return fmt.Errorf("completed answer lacks retained operation message")
		}
		var messageConversation, role string
		if err = tx.QueryRow(ctx, `SELECT conversation_id,role FROM messages WHERE message_id=?`, messageID.String).Scan(&messageConversation, &role); err != nil {
			return err
		}
		if messageConversation != ref.ConversationID || role != "assistant" {
			return fmt.Errorf("answer operation has no retained assistant chronology")
		}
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
	if answerID == "" {
		return fmt.Errorf("answer id is required")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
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
