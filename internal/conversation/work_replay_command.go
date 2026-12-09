package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type workReplayCommandRead struct {
	Found          bool
	Legacy         bool
	ConversationID seam.OpaqueID
	Admission      *workReplayRead
	Decision       *workReplayDecision
}

// readRetainedWorkCommand observes one command in one strict, immutable cut.
// Only the command posting is visited; candidate bodies are checksum-verified
// and the small identity fields are read under explicit bounds.
func (s *Store) readRetainedWorkCommand(ctx context.Context, conversation, command seam.OpaqueID) (out workReplayCommandRead, err error) {
	if conversation == "" || !boundedIdentity(string(command), 512) {
		return out, fmt.Errorf("work replay: exact command scope is required")
	}
	files, err := s.archiveFiles()
	if err != nil {
		return out, err
	}
	var candidates int
	var cutBytes int64
	var cutOrdinal int
	var bodyBytes int64
	var decodedBytes int64
	refusal := ""
	defer func() {
		cause := refusal
		if err != nil && cause == "" {
			var indexed *transcriptIndexError
			if errors.As(err, &indexed) {
				cause = string(indexed.Cause)
			} else {
				cause = "work_replay_command_unreadable"
			}
		}
		args := []any{"module", string(seam.ModuleConversation), "caller", "work_replay_command", "conversation_id", conversation,
			"command_id", command, "cut_bytes", cutBytes, "cut_ordinal", cutOrdinal, "candidate_count", candidates,
			"body_bytes", bodyBytes, "transcript_bytes_decoded", decodedBytes, "cause", cause}
		if err != nil {
			slog.Default().WarnContext(ctx, "work replay command lookup refused", args...)
		} else {
			slog.Default().DebugContext(ctx, "work replay command lookup", args...)
		}
	}()

	err = readTranscriptEvidence(ctx, files, string(conversation), "work_replay_command", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		defer func() {
			bodyBytes = read.receipt.TranscriptBytesRead
			decodedBytes = read.receipt.TranscriptBytesDecoded
		}()
		meta := read.pin.Metadata()
		cutBytes, cutOrdinal = meta.Binding.PrefixBytes, meta.Binding.LastOrdinal
		unknown := false
		if err := read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceBadCommand, Limit: 1}, func(transcriptIndexLocator) (bool, error) {
			unknown = true
			return false, nil
		}); err != nil {
			return err
		}
		if unknown {
			refusal = "legacy_command_identity_unknown"
			return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("legacy command identity is unknown")}
		}
		var matches []transcriptIndexLocator
		if err := read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByCommand, Key: string(command)}, func(loc transcriptIndexLocator) (bool, error) {
			matches = append(matches, loc)
			return true, nil
		}); err != nil {
			return err
		}
		candidates = len(matches)
		for _, loc := range matches {
			if err := ctx.Err(); err != nil {
				return err
			}
			if loc.Kind == "admission" {
				acceptedRaw, err := indexedWorkField(ctx, read, loc, []string{"accepted"}, seam.MaxJournalPayload)
				if err != nil {
					return err
				}
				bodyBytes += int64(len(acceptedRaw))
				var accepted seam.Accepted
				if err = json.Unmarshal(acceptedRaw, &accepted); err != nil || accepted.CommandID != command {
					refusal = "legacy_command_identity_unknown"
					return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: fmt.Errorf("retained command identity is unavailable")}
				}
				if out.Found {
					refusal = "duplicate_command"
					return errors.New("work replay: duplicate retained command")
				}
				out.Found, out.Legacy, out.ConversationID = true, true, conversation
				workRaw, err := indexedWorkField(ctx, read, loc, []string{"work_replay"}, seam.MaxWorkCommandBytes)
				if err != nil && err.Error() != "work replay: selected field is absent" {
					return err
				}
				if err != nil { // Older admissions have no work_replay field.
					continue
				}
				bodyBytes += int64(len(workRaw))
				if len(workRaw) != 0 && string(workRaw) != "null" {
					var payload workReplayPayload
					if err := json.Unmarshal(workRaw, &payload); err != nil {
						return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
					}
					originRaw, err := indexedWorkField(ctx, read, loc, []string{"origin"}, 1<<20)
					if err != nil {
						return err
					}
					bodyBytes += int64(len(originRaw))
					var origin seam.AcceptedOrigin
					if err := json.Unmarshal(originRaw, &origin); err != nil {
						return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
					}
					line := transcriptFileLine{Kind: loc.Kind, EntryID: loc.EntryID, ConversationID: string(conversation), OperationID: loc.OperationID,
						ConversationGeneration: loc.Generation, Accepted: acceptedRaw, WorkReplay: &payload, Origin: &origin}
					if err := validateWorkReplayLine(line); err != nil {
						return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
					}
					out.Legacy = false
				}
				continue
			}
			if loc.Kind != factKinds || loc.Fact != workDecisionFact {
				return &transcriptIndexError{Cause: transcriptIndexChecksumMismatch, Err: errors.New("command posting has unexpected kind")}
			}
			raw, err := indexedWorkField(ctx, read, loc, []string{"value"}, maxReplayDecisionBytes)
			if err != nil {
				return err
			}
			bodyBytes += int64(len(raw))
			var value workReplayDecision
			if err := json.Unmarshal(raw, &value); err != nil {
				return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
			}
			canonical, err := json.Marshal(value)
			if err != nil || !bytes.Equal(raw, canonical) {
				return &transcriptIndexError{Cause: transcriptIndexChecksumMismatch, Err: errors.New("retained decision is not canonical")}
			}
			if loc.EntryID != workDecisionEntryID(string(conversation), command) {
				return &transcriptIndexError{Cause: transcriptIndexChecksumMismatch, Err: errors.New("decision entry identity differs")}
			}
			if err := validateWorkReplayDecision(string(conversation), value); err != nil {
				return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
			}
			if out.Found {
				refusal = "duplicate_command"
				return errors.New("work replay: duplicate retained command")
			}
			out.Found, out.Decision, out.ConversationID = true, &value, conversation
		}
		return nil
	})
	if err != nil {
		return workReplayCommandRead{}, err
	}
	return out, nil
}
