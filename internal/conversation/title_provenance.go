package conversation

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const titleLimit = 80

// All existing metadata read/modify/write paths share this owner. Creation of
// a fresh, unpublished conversation has no competing metadata writer.
var conversationMetadataMu sync.Mutex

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

func createRootWithTitleSource(ctx context.Context, agent seam.OpaqueID, title, source string) (seam.ConversationCoordinate, error) {
	c := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: agent, HeadID: seam.NewOpaqueID()}
	return createRootWithTitleSourceAt(ctx, c, title, source)
}

// createRootWithTitleSourceAt lets a composing owner reserve the minted
// identity before the first transcript fact becomes visible.
func createRootWithTitleSourceAt(ctx context.Context, c seam.ConversationCoordinate, title, source string, authority ...conversationChildAuthority) (seam.ConversationCoordinate, error) {
	files, err := settledFiles()
	if err != nil {
		return c, err
	}
	id := string(c.ConversationID)
	now := time.Now().UTC()
	root := ConversationRoot{StandingAgentID: string(c.StandingAgentID), CreatedAt: now, AdmissionCoverageVersion: 1, OperatorGrantCoverage: 1}
	if len(authority) > 0 {
		root.ChildAuthority = &authority[0]
	}
	if err := files.AppendFact(ctx, id, factRoot, root); err != nil {
		return c, err
	}
	if err := files.AppendFact(ctx, id, factHead, makeHead(id, string(c.HeadID), 0, "", now)); err != nil {
		return c, err
	}
	if err := files.AppendFact(ctx, id, factMeta, ConversationMeta{Title: title, TitleSource: source, Revision: 1, RootID: id}); err != nil {
		return c, err
	}
	hub.bumpCatalog(ctx) // the new conversation is listed from its meta line on: every creator, host-made ones included
	return c, nil
}

// readConversationMeta is the conversation's last meta fact, from its saved
// summary when that still describes the transcript, else from a parse
// (meta_read.go).
func readConversationMeta(ctx context.Context, conversationID seam.OpaqueID) (ConversationMeta, error) {
	files, err := settledFiles()
	if err != nil {
		return ConversationMeta{}, err
	}
	meta, found, err := readMetaFrom(ctx, files, string(conversationID))
	if err == nil && !found {
		err = &NotFoundError{ConversationID: string(conversationID)}
	}
	return meta, err
}

func setPendingInputTitle(ctx context.Context, conversationID seam.OpaqueID, input seam.Content) (bool, error) {
	title := firstInputTitle(input)
	if title == "" {
		return false, nil
	}
	var derived bool // the list shows the title: tell the sidebar once the metadata lock is released
	defer func() {
		if derived {
			hub.bumpCatalog(ctx)
		}
	}()
	conversationMetadataMu.Lock()
	defer conversationMetadataMu.Unlock()
	meta, err := readConversationMeta(ctx, conversationID)
	if err != nil || meta.TitleSource != "pending" {
		return false, err
	}
	before := meta.TitleSource
	meta.Title, meta.TitleSource, meta.Revision = title, "derived", meta.Revision+1
	files, _ := settledFiles()
	err = files.AppendFact(ctx, string(conversationID), factMeta, meta)
	if err == nil {
		derived = true
		// title is already capped at titleLimit (80 runes) by firstInputTitle.
		slog.Default().Info("conversation title derived", "module", string(seam.ModuleConversation),
			"conversation_id", conversationID, "title_source_before", before, "title_source_after", meta.TitleSource,
			"title", title, "title_len", utf8.RuneCountInString(title), "revision", meta.Revision)
	}
	return true, err
}

// setManualTitle replaces the title as it is now with the operator's.
func setManualTitle(ctx context.Context, conversationID seam.OpaqueID, title string) error {
	conversationMetadataMu.Lock()
	defer conversationMetadataMu.Unlock()
	meta, err := readConversationMeta(ctx, conversationID)
	if err != nil {
		return err
	}
	meta.Title, meta.TitleSource, meta.Revision = title, "manual", meta.Revision+1
	files, _ := settledFiles()
	return files.AppendFact(ctx, string(conversationID), factMeta, meta)
}
