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
}

func withImportAnnouncement(ctx context.Context, value importAnnouncement) context.Context {
	return context.WithValue(ctx, importAnnouncementKey{}, value)
}

func importAnnouncementFrom(ctx context.Context) (importAnnouncement, bool) {
	value, ok := ctx.Value(importAnnouncementKey{}).(importAnnouncement)
	return value, ok
}

// importReasonText says, in the user's words, why the native thread was not
// resumed. Unknown codes still name themselves.
func importReasonText(reason string) string {
	switch reason {
	case "no_native_thread_recorded_import":
		return "no Codex thread was ever saved for this conversation"
	case "selection_changed_since_thread_import":
		return "another account, route or model answered since the last Codex thread"
	case "later_turn_thread_unrecorded_import":
		return "turns saved before Gormlin kept every Codex thread are not in the last saved thread"
	case "codex_refused_resume_import":
		return "Codex refused to resume the earlier thread"
	case "codex_answered_other_thread_import":
		return "Codex answered for a different thread"
	case "selected_binding_changed":
		return "the model or account changed since the last Codex turn"
	case "native_compaction_unresolved_import":
		return "an earlier Codex compaction did not finish"
	case "native_local_abandon_fresh_context":
		return "the earlier Codex thread was abandoned"
	case "operator_continued_saved_conversation":
		return "you continued from the saved conversation"
	case "operator_refreshed_native_tools":
		return "Codex's tools were refreshed"
	case "credential_changed_import":
		return "the Codex sign-in changed"
	case "native_home_changed_import":
		return "the Codex home changed"
	}
	return "the earlier Codex thread could not be resumed (" + reason + ")"
}

// logContextImport is the decision record for one prepared request. An import
// is a degradation (Codex's own thread and compaction are lost), so it warns.
func logContextImport(log *slog.Logger, announcement importAnnouncement) {
	r := announcement.report
	attrs := []any{"conversation_id", announcement.conversationID, "thread_id", announcement.threadID,
		"continuation_mode", announcement.mode, "continuation_reason", announcement.reason,
		"history_entries", r.Entries, "kept_entries", r.KeptEntries, "omitted_entries", r.OmittedEntries,
		"first_entry_pinned", r.FirstEntryPinned,
		"images_kept", r.ImagesKept, "images_omitted", r.ImagesOmitted, "tool_outputs_trimmed", r.ToolOutputsTrimmed,
		"estimated_history_tokens", r.EstimatedTokens, "history_budget_tokens", r.BudgetTokens,
		"window_tokens", r.WindowTokens, "window_source", r.WindowSource,
		"images_reencoded", r.ImagesReencoded, "request_bytes", r.RequestBytes}
	if announcement.codexError != "" {
		attrs = append(attrs, "codex_error", announcement.codexError)
	}
	switch {
	case announcement.mode == seam.ContinuationImport:
		log.Warn("codex: native thread not resumed; importing saved history", append(attrs, "effect", "the Codex thread and its compaction are lost; saved history is replayed")...)
	case r.ImagesReencoded > 0:
		log.Warn("codex: images shrunk to fit the Codex transport frame", append(attrs, "effect", "image quality reduced")...)
	default:
		log.Debug("codex: request context prepared", attrs...)
	}
}

// hostNoticeItemPrefix marks Gormlin's own notice text inside a committed
// Codex response. It is the user's durable record of what Codex was sent;
// later Codex imports drop it (stripHostNotices) so stale notes never
// reach the model as if the assistant had said them.
const hostNoticeItemPrefix = "gormlin-notice-codex-context-"

// importNoticeText is the user-facing account of the import, or "" when
// nothing was lost or changed.
func importNoticeText(announcement importAnnouncement) string {
	r := announcement.report
	lines := []string{}
	if announcement.mode == seam.ContinuationImport && r.Entries > 0 {
		lines = append(lines, "Codex started a fresh thread because "+importReasonText(announcement.reason)+
			", so Gormlin re-sent the saved conversation.")
		if r.bounded() {
			sent := fmt.Sprintf("the newest %d of %d saved exchanges", r.newestKept(), r.Entries)
			if r.FirstEntryPinned {
				sent = "the first exchange and " + sent
			}
			lines = append(lines, fmt.Sprintf("It sent %s (%s of a %dk budget). Left out: %s. Codex will not see what was left out unless you paste it again.",
				sent, approxTokens(r.EstimatedTokens), r.BudgetTokens/1000, r.leftOut()))
		} else {
			lines = append(lines, fmt.Sprintf("It sent all %d saved exchanges (%s).", r.Entries, approxTokens(r.EstimatedTokens)))
		}
	}
	if r.ImagesReencoded > 0 {
		lines = append(lines, fmt.Sprintf("%d image(s) were shrunk to fit Codex's %s request limit.", r.ImagesReencoded, megabytes(appserver.MaxRequestParamsBytes)))
	}
	if len(lines) == 0 {
		return ""
	}
	return "> **Codex context:** " + strings.Join(lines, " ") + "\n\n"
}

func approxTokens(n int) string {
	if n < 1000 {
		return "under 1k tokens"
	}
	return fmt.Sprintf("about %dk tokens", n/1000)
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

// stripHostNotices removes Gormlin's notice text from a historical response
// before it is imported into a fresh Codex thread.
func stripHostNotices(content seam.Content) seam.Content {
	blocks := make([]seam.ContentBlock, 0, len(content.Blocks))
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockText && strings.HasPrefix(block.ProviderItemID, hostNoticeItemPrefix) {
			continue
		}
		blocks = append(blocks, block)
	}
	return seam.Content{Blocks: blocks}
}
