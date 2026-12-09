package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AppendMessage durably prepares or exactly reuses one operation-scoped body.
// The result line publishes its pair. A retry retains the first assistant ID;
// a different operation can never inherit an abandoned generation's content.
func (f *TranscriptFiles) AppendMessage(ctx context.Context, message Message, generation int64, role, operationID string) (Message, TranscriptFileRef, error) {
	if err := ctx.Err(); err != nil {
		return Message{}, TranscriptFileRef{}, err
	}
	if operationID == "" {
		return Message{}, TranscriptFileRef{}, errors.New("prepared transcript message requires an operation; copied history uses AppendCopiedMessages")
	}
	if message.CreatedAt.IsZero() {
		message.CreatedAt = time.Now().UTC()
	}
	message.Generation, message.Role, message.OperationID = generation, role, operationID
	entry := TranscriptFileMessage{
		MessageID: message.MessageID, ConversationID: message.ConversationID, Generation: generation,
		Role: role, OperationID: operationID, Outcome: message.Outcome, CreatedAt: message.CreatedAt.UTC(),
		Content: append(json.RawMessage(nil), message.Content...), InboxItems: append([]seam.InboxItem(nil), message.InboxItems...),
		AcceptedAt: message.AcceptedAt, WorkingTurns: message.WorkingTurns, Provenance: message.Provenance,
		AgentDefinition: message.AgentDefinition, FinalAssistantReport: message.FinalAssistantReport,
		SentKeyframe: message.SentKeyframe, HostPromptAppends: append([]seam.HostPromptAppend(nil), message.HostPromptAppends...),
	}
	line := transcriptFileLine{EntryID: operationMessageEntryID(message.ConversationID, operationID, generation, role), Kind: "message",
		ConversationGeneration: generation, OperationID: operationID, Role: role, At: message.CreatedAt.UTC(), Message: &entry}
	ref, err := f.appendLineContext(ctx, message.ConversationID, line)
	if err != nil {
		return Message{}, TranscriptFileRef{}, err
	}
	retained, err := f.preparedMessage(ctx, message.ConversationID, ref)
	return retained, ref, err
}

// AppendResult stores a complete terminal result as a JSONL body entry. The
// caller keeps the returned reference.
func (f *TranscriptFiles) AppendResult(ctx context.Context, conversationID, operationID string, generation int64,
	result json.RawMessage, sentKeyframe *string, appends []seam.HostPromptAppend) (TranscriptFileRef, error) {
	if err := ctx.Err(); err != nil {
		return TranscriptFileRef{}, err
	}
	if len(result) == 0 || operationID == "" {
		return TranscriptFileRef{}, errors.New("conversation transcript result identity is incomplete")
	}
	line := transcriptFileLine{EntryID: resultEntryID(conversationID, operationID, generation), Kind: "result",
		ConversationGeneration: generation, OperationID: operationID,
		At: time.Now().UTC(), Result: append(json.RawMessage(nil), result...), SentKeyframe: sentKeyframe,
		HostPromptAppends: append([]seam.HostPromptAppend(nil), appends...)}
	return f.appendLineContext(ctx, conversationID, line)
}

// ReadEntry returns the transcript line a reference names.
func (f *TranscriptFiles) ReadEntry(ctx context.Context, conversationID string, ref TranscriptFileRef) (json.RawMessage, error) {
	var body json.RawMessage
	err := readTranscriptMessageRef(ctx, f, conversationID, ref, "read_entry", func(read *transcriptEvidenceRead, loc transcriptIndexLocator) error {
		switch loc.Kind {
		case "message":
			publication, report, err := transcriptIndexCommittedMembership(ctx, read.pin, loc)
			read.add(report)
			if err != nil {
				return err
			}
			if publication == 0 {
				return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("conversation transcript message is not committed")}
			}
			line, err := read.line(ctx, loc)
			if err != nil {
				return err
			}
			if line.Message == nil {
				return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("conversation transcript message body is missing")}
			}
			body = append(json.RawMessage(nil), line.Message.Content...)
		case "result":
			line, err := read.line(ctx, loc)
			if err != nil {
				return err
			}
			body = append(json.RawMessage(nil), line.Result...)
		default:
			return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("conversation transcript reference has an unsupported entry kind")}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return body, nil
}

// ReadMessage returns every field of the committed message line a reference
// names.
func (f *TranscriptFiles) ReadMessage(ctx context.Context, conversationID string, ref TranscriptFileRef) (Message, error) {
	var message Message
	err := readTranscriptMessageRef(ctx, f, conversationID, ref, "read_message", func(read *transcriptEvidenceRead, loc transcriptIndexLocator) error {
		if loc.Kind != "message" {
			return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: fmt.Errorf("conversation transcript message entry %s is missing", ref.EntryID)}
		}
		publication, report, err := transcriptIndexCommittedMembership(ctx, read.pin, loc)
		read.add(report)
		if err != nil {
			return err
		}
		if publication == 0 {
			return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("conversation transcript message is not committed")}
		}
		line, err := read.line(ctx, loc)
		if err != nil {
			return err
		}
		if line.Message == nil {
			return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("conversation transcript message body is missing")}
		}
		message, err = detachedMessage(line.Message)
		return err
	})
	if err != nil {
		return Message{}, err
	}
	return message, nil
}

func readTranscriptMessageRef(ctx context.Context, reader transcriptIndexReader, conversationID string, ref TranscriptFileRef, site string,
	visit func(*transcriptEvidenceRead, transcriptIndexLocator) error) (err error) {
	start := time.Now()
	opts := transcriptIndexReadOptions{Caller: site, Site: site, Reason: "entry_ref", Requirement: transcriptIndexStrict, ReadID: string(seam.NewOpaqueID()), Unsampled: true}
	read := transcriptEvidenceRead{receipt: transcriptIndexReceipt{Caller: site, Site: site, Reason: opts.Reason, ReadID: opts.ReadID, ConversationID: conversationID}}
	defer func() {
		r := &read.receipt
		r.Elapsed = time.Since(start)
		if r.Outcome == "" {
			r.Outcome = "found"
		}
		if err != nil {
			r.Outcome, r.Cause = "refused", transcriptIndexEvidenceUnreadable
			var typed *transcriptIndexError
			if errors.As(err, &typed) {
				r.Cause = typed.Cause
			}
		}
		level := slog.LevelInfo
		if err != nil {
			level = slog.LevelWarn
		}
		slog.Default().Log(ctx, level, transcriptIndexReadMessage, append(r.logArgs(), "entry_id", ref.EntryID,
			"ref_transcript_id", ref.TranscriptID)...)
	}()
	pin, report, err := reader.acquireTranscriptIndex(ctx, conversationID, opts)
	read.add(report)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := pin.Close(); closeErr != nil {
			err = errors.Join(err, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: closeErr})
		}
	}()
	read.pin = pin
	snapshot := pin.Metadata()
	read.receipt.TranscriptID = snapshot.Binding.Identity.TranscriptID
	read.receipt.SidecarVersion = snapshot.SidecarVersion
	read.receipt.CapturedEOF, read.receipt.PrefixBytes = snapshot.CapturedEOF, snapshot.Binding.PrefixBytes
	read.receipt.TotalEntries = snapshot.Binding.LastOrdinal
	if snapshot.Tail.Cause != "" {
		return &transcriptIndexError{Cause: snapshot.Tail.Cause}
	}
	if snapshot.CapturedEOF != snapshot.Binding.PrefixBytes {
		return &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
	}
	if ref.TranscriptID != snapshot.Binding.Identity.TranscriptID {
		return &transcriptIndexError{Cause: transcriptIndexSnapshotChanged, Err: errors.New("conversation transcript reference belongs to another transcript")}
	}
	loc, found, stats, err := pin.Locate(ctx, ref.EntryID)
	read.add(stats)
	if err != nil {
		return err
	}
	if !found {
		return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: fmt.Errorf("conversation transcript entry %s is missing", ref.EntryID)}
	}
	read.receipt.SelectedEntries = 1
	return visit(&read, loc)
}
