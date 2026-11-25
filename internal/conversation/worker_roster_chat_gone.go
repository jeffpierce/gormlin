package conversation

import (
	"context"
	"errors"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// rosterChatGoneNoted holds the child chats this process has already logged as gone, keyed by transcript root and
// conversation id, so a Board that rereads the roster on every push logs each one once.
var rosterChatGoneNoted sync.Map

// rosterChatGone reports whether metaErr says the child's chat has no transcript any more. A person may delete or
// archive any chat (gormlin:198), so that is a normal state: the roster shows the child from its job record rather
// than failing the whole page (gormlin_bugs:290). Every other meta error is a real fault and is not matched here.
func (s *Store) rosterChatGone(adm seam.ChildAdmission, metaErr error) bool {
	var missing *NotFoundError
	if !errors.As(metaErr, &missing) {
		return false
	}
	s.noteRosterChatGone(adm.WorkOriginID, adm.Child.ConversationID, adm.Source.ConversationID, metaErr)
	return true
}

// rosterTargetGone reports whether err, from reading the coordinate of the chat a child works in now (its own chat,
// or the one it continued in), is that chat having no transcript. It checks the chat itself rather than trusting
// the error's code, which other missing records share. When it is gone the row has no current target and says so.
func (s *Store) rosterTargetGone(ctx context.Context, row *seam.WorkerRosterRow, target seam.OpaqueID, err error) bool {
	if target == "" || !isConversationMissing(err) {
		return false
	}
	_, metaErr := readConversationMeta(ctx, target)
	var missing *NotFoundError
	if !errors.As(metaErr, &missing) {
		return false
	}
	row.ChatGone, row.CurrentTarget = true, nil
	s.noteRosterChatGone(row.WorkOriginID, target, row.ParentConversationID, err)
	return true
}

// rosterTypedMissing gives a roster read that still failed on a conversation with no transcript the typed missing
// code, keeping the untyped error's text as its cause, so the bridge reports a missing chat as such and never as a
// route outage. Every other error is returned as it is.
func rosterTypedMissing(err error) error {
	var missing *NotFoundError
	if !errors.As(err, &missing) {
		return err
	}
	return seam.TypedError{Code: seam.CodeConversationMissing, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:         "A chat this worker list names has no saved transcript.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "conversation_missing", Message: err.Error()}}
}

// noteRosterChatGone logs a gone child chat once per conversation per process.
func (s *Store) noteRosterChatGone(origin, conversation, parent seam.OpaqueID, cause error) {
	root := ""
	if s.transcriptFiles != nil {
		root = s.transcriptFiles.root
	}
	if _, seen := rosterChatGoneNoted.LoadOrStore(root+"\x00"+string(conversation), struct{}{}); seen {
		return
	}
	s.log.Info("conversation: worker roster child chat is gone", "module", string(seam.ModuleConversation),
		"conversation_id", conversation, "work_origin_id", origin, "parent_conversation_id", parent,
		"cause", cause.Error(), "effect", "row shown from its job record, chat is gone")
}
