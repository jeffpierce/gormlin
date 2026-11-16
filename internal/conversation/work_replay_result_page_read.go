package conversation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) scanResultPageConversation(ctx context.Context, conversation, origin seam.OpaqueID, producer seam.WorkProducerIdentity, originOperation seam.OpaqueID, inScope bool, visit func(retainedWorkResultSource) error) (err error) {
	files, err := s.archiveFiles()
	if err != nil {
		return err
	}
	file, path, id, info, epoch, err := openWorkReplaySnapshot(ctx, files, string(conversation))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	err = scanReplayLines(ctx, file, info.Size(), func(fields map[string]replayJSONSpan) error {
		line, err := replayLine(ctx, file, fields, string(conversation), id, origin, "", "")
		if err != nil || line.Kind != "admission" {
			return err
		}
		if line.Origin == nil || (line.Origin.Kind == "work" && (line.Origin.Work == nil || line.Origin.Work.WorkOriginID == "")) {
			if inScope {
				return fmt.Errorf("work result: legacy admission origin is unavailable")
			}
			return nil
		}
		if line.Origin.Work == nil || line.Origin.Work.WorkOriginID != origin {
			return nil
		}
		if !inScope || line.WorkReplay == nil {
			return fmt.Errorf("work result: child admission lineage is unavailable")
		}
		if err = validateWorkReplayLine(line); err != nil {
			return err
		}
		if line.Origin.Work.Producer != producer || line.Origin.Work.OriginKind != "child" || line.Origin.Work.OriginOperationID != originOperation {
			return fmt.Errorf("work result: retained child producer identity differs")
		}
		qualified, _, err := s.scanRetainedWorkCommand(ctx, line.WorkReplay.Command.CommandID)
		if err != nil {
			return err
		}
		a := qualified.Admission
		if !qualified.Found || qualified.Legacy || qualified.Decision != nil || a == nil || a.Legacy || qualified.ConversationID != conversation || a.Origin.Work == nil || a.Origin.Work.Producer != producer || a.Origin.Work.WorkOriginID != origin {
			return fmt.Errorf("work result: retained command is ambiguous")
		}
		if a.Result == nil {
			return nil
		}
		source := seam.ChildOutcomeSource{Key: childSourceProvider + ":" + string(a.Accepted.ReceiptID), Source: seam.ChildResultSource{Kind: childSourceProvider, OperationID: a.Accepted.OperationID, ReceiptID: a.Accepted.ReceiptID}}
		return visit(retainedWorkResultSource{Source: source, CommandID: line.WorkReplay.Command.CommandID})
	})
	if err == nil {
		err = verifyWorkReplaySnapshot(ctx, files, string(conversation), path, file, info, epoch)
	}
	return err
}
