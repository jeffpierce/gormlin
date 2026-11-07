// store_transcript.go owns the Store's read side of the seam.MessageStore port: loading a conversation's
// transcript, current or historical (an archived conversation kept readable for retained exports). Moved out
// of store.go, which keeps the Store, its setters, the commit and the receipt.

package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// LoadTranscript maps the transcript messages onto
// seam.TranscriptEntry pairs: the user message of a generation is the entry's
// Input and the assistant message of the same generation is its Response.
//
// SEAM GAP, mirrored from internal/message.s own notes: messages carry no
// per-message retry generation, terminal outcome, or receipt reference. MessageGeneration is therefore reported
// as seam.FirstMessageGeneration, Outcome as OutcomeCompleted (only completed
// commits write messages), and ReceiptID stays empty.
func (s *Store) LoadTranscript(ctx context.Context, conversationID seam.OpaqueID) (seam.Transcript, error) {
	var t Transcript
	var err error
	if s.transcriptFiles != nil {
		t, err = loadTranscriptWithFiles(ctx, string(conversationID), s.transcriptFiles)
	} else {
		t, err = LoadTranscript(ctx, s.homes, string(conversationID))
	}
	if err != nil {
		return seam.Transcript{}, err
	}
	return transcriptToSeam(t)
}

// LoadHistoricalTranscript is LoadTranscript that also reads an archived conversation, for retained exports
// (a Jobs run's transcript evidence) that must keep working after the operator archives the conversation.
func (s *Store) LoadHistoricalTranscript(ctx context.Context, conversationID seam.OpaqueID) (seam.Transcript, error) {
	out, err := s.LoadTranscript(ctx, conversationID)
	var missing *NotFoundError
	var typed seam.TypedError
	if err == nil || !(errors.As(err, &missing) || (errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing)) {
		return out, err
	}
	files, ferr := settledFiles(s.transcriptFiles)
	if ferr != nil {
		return out, err
	}
	view, verr := files.archiveView()
	if verr != nil {
		return out, err
	}
	t, lerr := loadTranscriptWithFiles(ctx, string(conversationID), view)
	if lerr != nil {
		var stillMissing *NotFoundError
		if errors.As(lerr, &stillMissing) {
			return out, err
		}
		return out, lerr
	}
	return transcriptToSeam(t)
}
