package conversation

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const titleLimit = 80

func firstInputTitle(input seam.Content) string {
	var parts []string
	for _, block := range input.Blocks {
		if block.Type == seam.ContentBlockText && block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	text := strings.Join(parts, " ")
	fields := strings.FieldsFunc(text, unicode.IsControl)
	text = strings.Join(fields, " ")
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return ""
	}
	for end, char := range text {
		if strings.ContainsRune(".!?", char) {
			after := end + len(string(char))
			next, _ := utf8.DecodeRuneInString(text[after:])
			if after == len(text) || unicode.IsSpace(next) {
				if end > 0 && end < titleLimit {
					text = text[:end]
				}
				break
			}
		}
	}
	runes := []rune(strings.TrimSpace(text))
	if len(runes) > titleLimit {
		runes = runes[:titleLimit-1]
		for len(runes) > 0 && runes[len(runes)-1] == ' ' {
			runes = runes[:len(runes)-1]
		}
		return string(runes) + "…"
	}
	return string(runes)
}

func createRootWithTitleSourceTx(ctx context.Context, tx *ledger.WriteTx, agent seam.OpaqueID, title, source string) (seam.ConversationCoordinate, error) {
	c := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: agent, HeadID: seam.NewOpaqueID()}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.Exec(ctx, `INSERT INTO conversations(conversation_id,standing_agent_id,created_at) VALUES(?,?,?)`, string(c.ConversationID), string(agent), now); err != nil {
		return c, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO conversation_heads(conversation_id,head_id,generation,committed_at,message_id) VALUES(?,?,0,?,NULL)`, string(c.ConversationID), string(c.HeadID), now); err != nil {
		return c, err
	}
	_, err := tx.Exec(ctx, `INSERT INTO conversation_metadata(conversation_id,title,metadata_revision,root_conversation_id,parent_conversation_id,branch_head_id,title_source) VALUES(?,?,1,?,NULL,NULL,?)`, string(c.ConversationID), title, string(c.ConversationID), source)
	return c, err
}

func setPendingInputTitleTx(ctx context.Context, tx *ledger.WriteTx, conversationID seam.OpaqueID, input seam.Content) (bool, error) {
	title := firstInputTitle(input)
	if title == "" {
		return false, nil
	}
	updated, err := tx.Exec(ctx, `UPDATE conversation_metadata SET title=?,title_source='derived',metadata_revision=metadata_revision+1
		WHERE conversation_id=? AND title_source='pending'`, title, string(conversationID))
	if err != nil {
		return false, err
	}
	count, err := updated.RowsAffected()
	return count == 1, err
}

func setManualTitleTx(ctx context.Context, tx *ledger.WriteTx, conversationID seam.OpaqueID, expectedRevision int64, title string) (bool, error) {
	updated, err := tx.Exec(ctx, `UPDATE conversation_metadata SET title=?,title_source='manual',metadata_revision=metadata_revision+1
		WHERE conversation_id=? AND metadata_revision=?`, title, string(conversationID), expectedRevision)
	if err != nil {
		return false, err
	}
	count, err := updated.RowsAffected()
	return count == 1, err
}
