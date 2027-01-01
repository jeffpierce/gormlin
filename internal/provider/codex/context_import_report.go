package codex

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type importAnnouncementKey struct{}

// importAnnouncement carries what the dispatch actually sent to the turn
// loop, so the user sees the import on the same turn it happens.
type importAnnouncement struct {
	mode           string
	reason         string
	report         contextImportReport
	conversationID string
	threadID       string
	// codexError is Codex's own answer when it refused the resume.
	codexError string
	// summaryBytes is the size of the saved summary a new thread starts from
	// (0 when no summary covers any of the conversation).
	summaryBytes int
}

func withImportAnnouncement(ctx context.Context, value importAnnouncement) context.Context {
	return context.WithValue(ctx, importAnnouncementKey{}, value)
}

func importAnnouncementFrom(ctx context.Context) (importAnnouncement, bool) {
	value, ok := ctx.Value(importAnnouncementKey{}).(importAnnouncement)
	return value, ok
}

// importReasonText says, in the user's words, why Codex started a new thread.
// Unknown codes still name themselves.
func importReasonText(reason string) string {
	switch reason {
	case "no_native_thread_recorded_import":
		return "no Codex thread was ever saved for this conversation"
	case "selection_changed_since_thread_import":
		return "another account or route answered since the last Codex thread"
	case "later_turn_thread_unrecorded_import":
		return "turns saved before Gormlin kept every Codex thread are not in the last saved thread"
	case "codex_refused_resume_import":
		return "Codex refused to resume the earlier thread"
	case "codex_answered_other_thread_import":
		return "Codex answered for a different thread"
	case "selected_account_or_route_changed":
		return "the account or route changed since the last Codex turn"
	case "native_local_abandon_fresh_context":
		return "the earlier Codex thread was abandoned"
	case "operator_continued_saved_conversation":
		return "you continued from the saved conversation"
	case "credential_changed_import":
		return "the Codex sign-in changed"
	case "native_home_changed_import":
		return "the Codex home changed"
	}
	return "the earlier Codex thread could not be resumed (" + reason + ")"
}

// logContextImport is the decision record for one prepared request. A new
// thread does not continue the earlier Codex thread or its compaction, so it
// warns, and says what the thread starts from instead.
func logContextImport(log *slog.Logger, announcement importAnnouncement) {
	r := announcement.report
	attrs := []any{"conversation_id", announcement.conversationID, "thread_id", announcement.threadID,
		"continuation_mode", announcement.mode, "continuation_reason", announcement.reason,
		"summary_bytes", announcement.summaryBytes, "saved_history_sent", r.HistoryEntriesSent > 0,
		"history_entries_sent", r.HistoryEntriesSent, "history_image_notes", r.HistoryImageNotes, "history_foreign_parts_omitted", r.HistoryPartsOmitted,
		"history_goal_blocks_omitted", r.HistoryGoalBlocksOmitted, "history_document_handles", r.HistoryDocumentHandles,
		"images_reencoded", r.ImagesReencoded, "request_bytes", r.RequestBytes}
	if announcement.codexError != "" {
		attrs = append(attrs, "codex_error", announcement.codexError)
	}
	switch {
	case announcement.mode == seam.ContinuationImport:
		log.Warn("codex: native thread not resumed; new thread starts from Gormlin's prepared context", append(attrs,
			"effect", "the earlier Codex thread and its compaction are not continued; the saved summary and the rows it does not cover are sent instead")...)
	case r.ImagesReencoded > 0:
		log.Warn("codex: images shrunk to fit the Codex transport frame", append(attrs, "effect", "image quality reduced")...)
	default:
		log.Debug("codex: request context prepared", attrs...)
	}
}

// hostNoticeItemPrefix marks Gormlin's own notice text inside a committed
// Codex response: the user's durable record of how the thread started.
const hostNoticeItemPrefix = "gormlin-notice-codex-context-"

// importNoticeText is the user-facing account of a new thread or a shrunk
// image, or "" when nothing changed.
func importNoticeText(announcement importAnnouncement) string {
	r := announcement.report
	lines := []string{}
	if announcement.mode == seam.ContinuationImport && (announcement.summaryBytes > 0 || r.HistoryEntriesSent > 0) {
		lines = append(lines, "Codex started a new thread because "+importReasonText(announcement.reason)+
			"; "+seedText(announcement.summaryBytes, r.HistoryEntriesSent)+".")
	}
	if r.ImagesReencoded > 0 {
		lines = append(lines, fmt.Sprintf("%d image(s) were shrunk to fit Codex's %s request limit.", r.ImagesReencoded, megabytes(appserver.MaxRequestParamsBytes)))
	}
	if len(lines) == 0 {
		return ""
	}
	return "> **Codex context:** " + strings.Join(lines, " ") + "\n\n"
}

// announceImport writes the notice as the first text of this turn's answer.
// Text (not a live card) is what the committed response keeps, so the chat
// still says what Codex was not sent after the turn ends and after reload.
func (e turnEmitter) announceImport(ctx context.Context, req seam.DispatchRequest) *turnExit {
	announcement, ok := importAnnouncementFrom(ctx)
	if !ok {
		return nil
	}
	text := importNoticeText(announcement)
	if text == "" {
		return nil
	}
	itemID := hostNoticeItemPrefix + string(seam.NewOpaqueID())
	delta := seam.TextContent(text)
	delta.Blocks[0].ProviderItemID = itemID
	if err := e.a.emit(e.sink, e.seq, e.messageID, seam.StreamContentDelta, &delta, &itemID, false, nil); err != nil {
		return e.exit(fmt.Errorf("codex: emit context notice: %w", err))
	}
	e.log.Info("codex: context notice shown", e.coordinates("continuation_reason", announcement.reason, "item_id", itemID)...)
	return nil
}
