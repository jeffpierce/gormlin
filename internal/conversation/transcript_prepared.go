package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const transcriptPreparedUncommitted transcriptIndexCause = "prepared_message_uncommitted"

// Only a writer may inspect provisional bodies. Outside its transaction, a
// prepared-message lookup uses the pinned index and requires committed membership.
func (f *TranscriptFiles) preparedMessage(ctx context.Context, conversationID string, ref TranscriptFileRef) (Message, error) {
	if w, _ := ctx.Value(transcriptWriterKey{}).(*transcriptIndexWriter); w != nil && w.files == f && w.id == conversationID {
		beforeTranscript, beforeMetadata := w.receipt.TranscriptBytesRead, w.receipt.MetadataBytesRead
		line, found, err := w.lookup(ctx, ref.EntryID)
		if err == nil && (!found || line.TranscriptID != ref.TranscriptID || line.Message == nil) {
			err = &transcriptIndexError{Cause: transcriptIndexUnavailable,
				Err: fmt.Errorf("prepared transcript message %s is unavailable", ref.EntryID)}
		}
		var message Message
		if err == nil {
			message, err = detachedMessage(line.Message)
		}
		logPreparedMessageRead(ctx, ref, w.receipt.TranscriptBytesRead-beforeTranscript,
			w.receipt.MetadataBytesRead-beforeMetadata, err)
		if err != nil {
			return Message{}, err
		}
		return message, nil
	}
	return indexedPreparedMessage(ctx, f, conversationID, ref)
}

func indexedPreparedMessage(ctx context.Context, reader transcriptIndexReader, conversationID string, ref TranscriptFileRef) (message Message, err error) {
	var transcriptBytesRead, metadataBytesRead int64
	err = readTranscriptEvidence(ctx, reader, conversationID, "prepared_message", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		if ref.TranscriptID != read.pin.Metadata().Binding.Identity.TranscriptID {
			return &transcriptIndexError{Cause: transcriptIndexSnapshotChanged, Err: fmt.Errorf("reference transcript does not match pinned transcript")}
		}
		loc, ok, locateReport, lookupErr := read.pin.Locate(ctx, ref.EntryID)
		read.add(locateReport)
		transcriptBytesRead += locateReport.TranscriptBytesRead
		metadataBytesRead += locateReport.MetadataBytesRead
		if lookupErr != nil {
			return lookupErr
		}
		if !ok || loc.Kind != "message" {
			return &transcriptIndexError{Cause: transcriptIndexUnavailable,
				Err: fmt.Errorf("prepared transcript message %s is unavailable", ref.EntryID)}
		}
		publication, membershipReport, membershipErr := transcriptIndexCommittedMembership(ctx, read.pin, loc)
		read.add(membershipReport)
		transcriptBytesRead += membershipReport.TranscriptBytesRead
		metadataBytesRead += membershipReport.MetadataBytesRead
		if membershipErr != nil {
			return membershipErr
		}
		if publication == 0 {
			return &transcriptIndexError{Cause: transcriptPreparedUncommitted,
				Err: fmt.Errorf("prepared transcript message %s has no committed publication", ref.EntryID)}
		}
		line, lineReport, lineErr := read.pin.ReadLine(ctx, loc)
		read.add(lineReport)
		transcriptBytesRead += lineReport.TranscriptBytesRead
		metadataBytesRead += lineReport.MetadataBytesRead
		if lineErr != nil {
			return lineErr
		}
		message, lineErr = detachedMessage(line.Message)
		return lineErr
	})
	logPreparedMessageRead(ctx, ref, transcriptBytesRead, metadataBytesRead, err)
	if err != nil {
		return Message{}, err
	}
	return message, nil
}

func logPreparedMessageRead(ctx context.Context, ref TranscriptFileRef, transcriptBytes, metadataBytes int64, err error) {
	outcome := "read"
	var cause transcriptIndexCause
	if err != nil {
		outcome = "refused"
		var typed *transcriptIndexError
		if errors.As(err, &typed) {
			cause = typed.Cause
		} else {
			cause = transcriptIndexEvidenceUnreadable
		}
	}
	slog.DebugContext(ctx, transcriptIndexReadMessage,
		"module", string(seam.ModuleConversation), "caller", "prepared_message", "site", "prepared_message",
		"reason", "reference_lookup", "entry_id", ref.EntryID, "transcript_id", ref.TranscriptID,
		"transcript_bytes_read", transcriptBytes, "metadata_bytes_read", metadataBytes,
		"outcome", outcome, "cause", string(cause))
}
