package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type workReplayCommandRead struct {
	Found          bool
	Legacy         bool
	ConversationID seam.OpaqueID
	Admission      *workReplayRead
	Decision       *workReplayDecision
}

// readRetainedWorkCommand observes a command in one exact retained transcript.
// A false result says nothing about any other conversation or deleted history.
func (s *Store) readRetainedWorkCommand(ctx context.Context, conversation, command seam.OpaqueID) (out workReplayCommandRead, err error) {
	if conversation == "" || command == "" {
		return out, fmt.Errorf("work replay: exact command scope is required")
	}
	files, err := s.archiveFiles()
	if err != nil {
		return out, err
	}
	file, path, id, info, epoch, err := openWorkReplaySnapshot(ctx, files, string(conversation))
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	var workOrigin seam.OpaqueID
	var sequence uint64
	err = scanReplayLines(ctx, file, info.Size(), func(fields map[string]replayJSONSpan) error {
		line, err := replayLine(ctx, file, fields, string(conversation), id, "", command, "")
		if err != nil {
			return err
		}
		if line.Kind == factKinds && line.Fact == workDecisionFact {
			decision, found, err := readWorkDecisionFact(ctx, file, fields["value"], string(conversation), line.EntryID, command)
			if err != nil || !found {
				return err
			}
			if out.Found {
				return fmt.Errorf("work replay: duplicate retained command")
			}
			out.Found, out.Decision, out.ConversationID = true, decision, conversation
			return nil
		}
		if line.Kind != "admission" {
			return nil
		}
		var accepted seam.Accepted
		if err := json.Unmarshal(line.Accepted, &accepted); err != nil || accepted.CommandID == "" {
			return fmt.Errorf("work replay: retained command identity is unavailable")
		}
		if accepted.CommandID != command {
			return nil
		}
		if out.Found {
			return fmt.Errorf("work replay: duplicate retained command")
		}
		out.Found, out.Legacy, out.ConversationID = true, line.WorkReplay == nil, conversation
		if line.WorkReplay != nil {
			if err := validateWorkReplayLine(line); err != nil {
				return err
			}
			workOrigin, sequence = line.WorkReplay.Command.WorkOriginID, line.WorkReplay.Sequence
		}
		return nil
	})
	if err == nil {
		err = verifyWorkReplaySnapshot(ctx, files, string(conversation), path, file, info, epoch)
	}
	if err == nil && workOrigin != "" {
		var admission workReplayRead
		admission, err = s.readRetainedWorkAdmission(ctx, conversation, workOrigin, command, sequence)
		if err == nil && !admission.Found {
			err = fmt.Errorf("work replay: retained admission changed during inspection")
		}
		if err == nil {
			out.Admission = &admission
			err = verifyWorkReplaySnapshot(ctx, files, string(conversation), path, file, info, epoch)
		}
	}
	if err != nil {
		return workReplayCommandRead{}, err
	}
	return out, nil
}
