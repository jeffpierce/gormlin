package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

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
	SchemaVersion     string
	OperationID       seam.OpaqueID
	CommandID         seam.OpaqueID
	ConversationID    seam.OpaqueID
	StandingAgentID   seam.OpaqueID
	MessageID         seam.OpaqueID
	MessageGeneration int
	ReceiptID         seam.OpaqueID
	Outcome           seam.Outcome
}

func (s *Store) readRetainedWorkAdmission(ctx context.Context, conversation, origin, command seam.OpaqueID, sequence uint64) (out workReplayRead, err error) {
	if conversation == "" || origin == "" || command == "" || sequence == 0 {
		return out, fmt.Errorf("work replay: exact scope is required")
	}
	files, err := s.archiveFiles()
	if err != nil {
		return out, err
	}
	file, path, id, info, err := openWorkReplaySnapshot(ctx, files, string(conversation))
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	var operation seam.OpaqueID
	var ordinal, admissionOrdinal int64
	err = scanReplayLines(ctx, file, info.Size(), func(fields map[string]replayJSONSpan) error {
		line, lineErr := replayLine(ctx, file, fields, string(conversation), id, origin, command, "")
		if lineErr != nil {
			return lineErr
		}
		ordinal++
		if line.Kind != "admission" {
			return nil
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
			// Such a legacy line cannot be attributed away from this origin.
			out.Legacy = true
		}
		matchesOrigin := work != nil && work.WorkOriginID == origin
		matchesCommand := accepted.CommandID == command
		if !matchesOrigin && !matchesCommand {
			return nil
		}
		if line.WorkReplay == nil {
			out.Legacy = true
			return nil
		}
		if matchesCommand && (!matchesOrigin || line.WorkReplay.Sequence != sequence) {
			return admissionConflict("work_replay_command_used", "This work command belongs to another retained invocation.")
		}
		if !matchesOrigin || line.WorkReplay.Sequence != sequence {
			return nil
		}
		if line.WorkReplay.Command.CommandID != command {
			return admissionConflict("work_replay_origin_used", "This work sequence belongs to another retained command.")
		}
		if out.Found {
			return fmt.Errorf("work replay: duplicate retained invocation")
		}
		out.Found, out.Command, out.Sequence = true, line.WorkReplay.Command, line.WorkReplay.Sequence
		accepted.OperatorGrant = line.OperatorGrant.Clone()
		out.Accepted, out.Origin, operation, admissionOrdinal = accepted, *line.Origin, accepted.OperationID, ordinal
		return nil
	})
	if err == nil && out.Found {
		ordinal = 0
		err = scanReplayLines(ctx, file, info.Size(), func(fields map[string]replayJSONSpan) error {
			line, lineErr := replayLine(ctx, file, fields, string(conversation), id, origin, command, operation)
			if lineErr != nil {
				return lineErr
			}
			ordinal++
			if line.Kind != "result" || line.OperationID != string(operation) {
				return nil
			}
			result, resultErr := replayResultEvidence(ctx, file, fields["result"])
			if resultErr != nil {
				return fmt.Errorf("work replay: unreadable terminal result: %w", resultErr)
			}
			if ordinal <= admissionOrdinal || out.Result != nil || result.SchemaVersion != seam.SchemaResult || result.OperationID != operation || result.CommandID != out.Accepted.CommandID || result.ConversationID != conversation || result.StandingAgentID != out.Accepted.StandingAgentID || result.MessageID != out.Accepted.MessageID || result.MessageGeneration != out.Accepted.MessageGeneration || result.ReceiptID != out.Accepted.ReceiptID {
				return fmt.Errorf("work replay: conflicting terminal result")
			}
			out.Result = &result
			return nil
		})
	}
	if err == nil {
		err = verifyWorkReplaySnapshot(files, string(conversation), path, file, info)
	}
	if err != nil {
		return workReplayRead{}, err
	}
	return out, nil
}
