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

func createRootWithTitleSourceTx(ctx context.Context, _ *ledger.WriteTx, agent seam.OpaqueID, title, source string) (seam.ConversationCoordinate, error) {
	c := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: agent, HeadID: seam.NewOpaqueID()}
	files, err := settledFiles()
	if err != nil {
		return c, err
	}
	id := string(c.ConversationID)
	now := time.Now().UTC()
	if err := files.AppendFact(ctx, id, factRoot, ConversationRoot{StandingAgentID: string(agent), CreatedAt: now}); err != nil {
		return c, err
	}
	if err := files.AppendFact(ctx, id, factHead, makeHead(id, string(c.HeadID), 0, "", now)); err != nil {
		return c, err
	}
	return c, files.AppendFact(ctx, id, factMeta, ConversationMeta{Title: title, TitleSource: source, Revision: 1, RootID: id})
}

func readConversationMeta(ctx context.Context, conversationID seam.OpaqueID) (ConversationMeta, error) {
	var meta ConversationMeta
	files, err := settledFiles()
	if err != nil {
		return meta, err
	}
	found, err := files.ReadFact(ctx, string(conversationID), factMeta, &meta)
	if err == nil && !found {
		err = &NotFoundError{ConversationID: string(conversationID)}
	}
	return meta, err
}

func setPendingInputTitleTx(ctx context.Context, _ *ledger.WriteTx, conversationID seam.OpaqueID, input seam.Content) (bool, error) {
	title := firstInputTitle(input)
	if title == "" {
		return false, nil
	}
	meta, err := readConversationMeta(ctx, conversationID)
	if err != nil || meta.TitleSource != "pending" {
		return false, err
	}
	meta.Title, meta.TitleSource, meta.Revision = title, "derived", meta.Revision+1
	files, _ := settledFiles()
	return true, files.AppendFact(ctx, string(conversationID), factMeta, meta)
}

func setManualTitleTx(ctx context.Context, _ *ledger.WriteTx, conversationID seam.OpaqueID, expectedRevision int64, title string) (bool, error) {
	meta, err := readConversationMeta(ctx, conversationID)
	if err != nil || meta.Revision != expectedRevision {
		return false, err
	}
	meta.Title, meta.TitleSource, meta.Revision = title, "manual", meta.Revision+1
	files, _ := settledFiles()
	return true, files.AppendFact(ctx, string(conversationID), factMeta, meta)
}
