package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// workReplayRead is a scoped observation. Missing alone never authorizes work.
type workReplayRead struct {
	Found    bool
	Legacy   bool
	Command  seam.WorkDispatchCommand
	Sequence uint64
	Accepted seam.Accepted
	Origin   seam.AcceptedOrigin
	Result   *workReplayOutcome
}

// workReplayOutcome is identity/status evidence, not a reconstructed result
// body. The complete canonical result remains in the transcript.
type workReplayOutcome struct {
	SchemaVersion     string        `json:"schema_version"`
	OperationID       seam.OpaqueID `json:"operation_id"`
	CommandID         seam.OpaqueID `json:"command_id"`
	ConversationID    seam.OpaqueID `json:"conversation_id"`
	StandingAgentID   seam.OpaqueID `json:"standing_agent_id"`
	MessageID         seam.OpaqueID `json:"message_id"`
	MessageGeneration int           `json:"message_generation"`
	ReceiptID         seam.OpaqueID `json:"receipt_id"`
	Outcome           seam.Outcome  `json:"outcome"`
}

func (s *Store) readRetainedWorkAdmission(ctx context.Context, conversation, origin, command seam.OpaqueID, sequence uint64) (out workReplayRead, err error) {
	if conversation == "" || origin == "" || command == "" || sequence == 0 {
		return out, fmt.Errorf("work replay: exact scope is required")
	}
	files, err := s.archiveFiles()
	if err != nil {
		return out, err
	}
	files, err = workReplayReadPlacement(files, string(conversation))
	if err != nil {
		return out, err
	}
	var selected []string
	var cut transcriptIndexSnapshot
	var receipt transcriptIndexReceipt
	started := time.Now()
	err = readTranscriptEvidence(ctx, files, string(conversation), "work_replay_admission", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		defer func() { receipt = read.receipt }()
		cut = read.pin.Metadata()
		// Unknown-origin admissions cannot safely be attributed elsewhere. Keep
		// their historical conservative refusal while avoiding all other lines.
		refs, err := read.ordered(ctx,
			transcriptIndexQuery{Posting: transcriptIndexByCommand, Key: string(command)},
			transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceWorkOrigin(origin)},
			transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceUnknownOrigin},
		)
		if err != nil {
			return err
		}
		var operation seam.OpaqueID
		var admissionOrdinal int
		for _, loc := range refs {
			if loc.Kind != "admission" {
				continue
			}
			selected = append(selected, fmt.Sprintf("%d:%s", loc.Ordinal, loc.EntryID))
			line, err := read.line(ctx, loc)
			if err != nil {
				return err
			}
			var accepted seam.Accepted
			if err := json.Unmarshal(line.Accepted, &accepted); err != nil {
				return fmt.Errorf("work replay: unreadable admission: %w", err)
			}
			var work *seam.AcceptedWorkOrigin
			if line.Origin != nil {
				work = line.Origin.Work
			}
			if line.WorkReplay != nil {
				if err := validateWorkReplayLine(line); err != nil {
					return err
				}
			} else if line.Origin == nil || (line.Origin.Kind == "work" && (work == nil || work.WorkOriginID == "")) {
				out.Legacy = true
			}
			matchesOrigin := work != nil && work.WorkOriginID == origin
			matchesCommand := accepted.CommandID == command
			if !matchesOrigin && !matchesCommand {
				continue
			}
			if line.WorkReplay == nil {
				out.Legacy = true
				continue
			}
			if matchesCommand && (!matchesOrigin || line.WorkReplay.Sequence != sequence) {
				return admissionConflict("work_replay_command_used", "This work command belongs to another retained invocation.")
			}
			if !matchesOrigin || line.WorkReplay.Sequence != sequence {
				continue
			}
			if line.WorkReplay.Command.CommandID != command {
				return admissionConflict("work_replay_origin_used", "This work sequence belongs to another retained command.")
			}
			if out.Found {
				return fmt.Errorf("work replay: duplicate retained invocation")
			}
			out.Found, out.Command, out.Sequence = true, line.WorkReplay.Command, line.WorkReplay.Sequence
			accepted.OperatorGrant = line.OperatorGrant.Clone()
			out.Accepted, out.Origin, operation, admissionOrdinal = accepted, *line.Origin, accepted.OperationID, loc.Ordinal
		}
		if !out.Found {
			return nil
		}
		return read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByOperation, Key: string(operation)}, func(loc transcriptIndexLocator) (bool, error) {
			if loc.Kind != "result" || loc.OperationID != string(operation) {
				return true, nil
			}
			selected = append(selected, fmt.Sprintf("%d:%s", loc.Ordinal, loc.EntryID))
			line, err := read.line(ctx, loc)
			if err != nil {
				return false, err
			}
			var evidence struct {
				workReplayOutcome
				Causal struct {
					CommandID seam.OpaqueID `json:"command_id"`
				} `json:"causal"`
			}
			if err := json.Unmarshal(line.Result, &evidence); err != nil {
				return false, fmt.Errorf("work replay: unreadable terminal result: %w", err)
			}
			result := evidence.workReplayOutcome
			result.CommandID = evidence.Causal.CommandID
			if loc.Ordinal <= admissionOrdinal || out.Result != nil || result.SchemaVersion != seam.SchemaResult || result.OperationID != operation || result.CommandID != out.Accepted.CommandID || result.ConversationID != conversation || result.StandingAgentID != out.Accepted.StandingAgentID || result.MessageID != out.Accepted.MessageID || result.MessageGeneration != out.Accepted.MessageGeneration || result.ReceiptID != out.Accepted.ReceiptID {
				return false, fmt.Errorf("work replay: conflicting terminal result")
			}
			switch result.Outcome {
			case seam.OutcomeCompleted, seam.OutcomeFailed, seam.OutcomeCancelled, seam.OutcomeHeld, seam.OutcomeInterrupted:
				out.Result = &result
			default:
				return false, fmt.Errorf("work replay: retained result outcome is unavailable")
			}
			return true, nil
		})
	})
	var cause string
	if err != nil {
		cause = string(sidecarCause(err))
		if cause == "" {
			cause = string(transcriptIndexEvidenceUnreadable)
		}
	}
	loggedRefs := selected
	if len(loggedRefs) > 32 {
		loggedRefs = loggedRefs[:32]
	}
	// Keep the receipt correlated with the strict cut and exact posting refs.
	// Ref IDs and byte counts are safe; transcript payloads never enter logs.
	slog.DebugContext(ctx, "work replay indexed admission read", "module", string(seam.ModuleConversation),
		"conversation_id", conversation, "origin_id", origin, "command_id", command,
		"captured_eof", cut.CapturedEOF, "prefix_bytes", cut.Binding.PrefixBytes, "cut_entries", cut.Binding.LastOrdinal,
		"selected_ref_count", len(selected), "selected_refs", loggedRefs, "transcript_bytes_read", receipt.TranscriptBytesRead,
		"transcript_bytes_decoded", receipt.TranscriptBytesDecoded, "cause", cause, "elapsed_ms", time.Since(started).Milliseconds())
	if err != nil {
		return workReplayRead{}, err
	}
	return out, nil
}

func workReplayReadPlacement(files *TranscriptFiles, conversation string) (*TranscriptFiles, error) {
	active, _, err := files.path(conversation)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(active); err == nil {
		return files, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	archived, err := files.archivePath(conversation)
	if err != nil {
		return nil, err
	}
	plain, compressed, err := archivedForms(archived)
	if err != nil || (!plain && !compressed) {
		return files, err
	}
	return files.archiveView()
}
