package conversation

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) scanDecisionPageConversation(ctx context.Context, conversation, origin seam.OpaqueID, producer seam.WorkProducerIdentity, inScope bool, out *workReplayDecisionPage, visit func(seam.ChildOutcomeSource) error) (err error) {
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
		if err != nil {
			return err
		}
		if line.Kind == "admission" {
			if line.Origin == nil || (line.Origin.Kind == "work" && (line.Origin.Work == nil || line.Origin.Work.WorkOriginID == "")) {
				out.AdmissionUnknown = out.AdmissionUnknown || inScope
				return nil
			}
			if line.Origin.Work == nil || line.Origin.Work.WorkOriginID != origin {
				return nil
			}
			if !inScope {
				return fmt.Errorf("work replay: retained child admission is outside its successor chain")
			}
			if line.WorkReplay == nil {
				out.AdmissionUnknown = true
				return nil
			}
			if err := validateWorkReplayLine(line); err != nil {
				return err
			}
			if line.Origin.Work.Producer != producer {
				return fmt.Errorf("work replay: retained admission producer differs")
			}
			qualified, _, qualifyErr := s.scanRetainedWorkCommand(ctx, line.WorkReplay.Command.CommandID)
			if qualifyErr != nil {
				return qualifyErr
			}
			if !qualified.Found || qualified.Admission == nil || qualified.Decision != nil || qualified.ConversationID != conversation ||
				qualified.Admission.Origin.Work == nil || qualified.Admission.Origin.Work.WorkOriginID != origin || qualified.Admission.Origin.Work.Producer != producer {
				return fmt.Errorf("work replay: retained child admission is ambiguous")
			}
			if qualified.Admission.Legacy {
				out.AdmissionUnknown = true
				return nil
			}
			out.HasAdmission = true
			out.HasFinishedAdmission = out.HasFinishedAdmission || qualified.Admission.Result != nil
			out.HasUnfinishedAdmission = out.HasUnfinishedAdmission || qualified.Admission.Result == nil
			return nil
		}
		if line.Kind != factKinds || line.Fact != workDecisionFact {
			return nil
		}
		source, found, err := readWorkDecisionSummary(ctx, file, fields["value"], origin, producer)
		if err != nil || !found {
			return err
		}
		if !inScope {
			return fmt.Errorf("work replay: retained child decision is outside its successor chain")
		}
		return visit(source)
	})
	if err == nil {
		err = verifyWorkReplaySnapshot(ctx, files, string(conversation), path, file, info, epoch)
	}
	return err
}

func readWorkDecisionSummary(ctx context.Context, file *os.File, span replayJSONSpan, origin seam.OpaqueID, producer seam.WorkProducerIdentity) (source seam.ChildOutcomeSource, found bool, err error) {
	fields, err := replayFields(ctx, file, span, "version", "producer", "decision")
	if err != nil {
		return source, false, err
	}
	d, err := replayFields(ctx, file, fields["decision"], "work_origin_id", "receipt_id", "command", "observation")
	if err != nil {
		return source, false, err
	}
	c, err := replayFields(ctx, file, d["command"], "command_id", "work_origin_id")
	if err != nil {
		return source, false, err
	}
	observation, err := replayFields(ctx, file, d["observation"], "operation_id")
	if err != nil {
		return source, false, err
	}
	var version int
	var savedProducer seam.WorkProducerIdentity
	var savedOrigin, commandOrigin, command, receipt, operation seam.OpaqueID
	for _, field := range []struct {
		span replayJSONSpan
		out  any
	}{
		{fields["version"], &version}, {fields["producer"], &savedProducer}, {d["work_origin_id"], &savedOrigin},
		{d["receipt_id"], &receipt}, {c["command_id"], &command}, {c["work_origin_id"], &commandOrigin}, {observation["operation_id"], &operation},
	} {
		if err = replayField(file, field.span, field.out, 64<<10); err != nil {
			return source, false, err
		}
	}
	if version != 1 || !validProducerIdentity(savedProducer) || !boundedIdentity(string(savedOrigin), 512) || savedOrigin != commandOrigin ||
		!boundedIdentity(string(command), 512) || !boundedIdentity(string(receipt), 512) || !boundedIdentity(string(operation), 512) {
		return source, false, fmt.Errorf("work replay: incomplete decision source identity")
	}
	if savedOrigin != origin {
		return source, false, nil
	}
	if savedProducer != producer {
		return source, false, fmt.Errorf("work replay: retained decision producer differs")
	}
	source = seam.ChildOutcomeSource{Key: childSourceAdmission + ":" + string(receipt),
		Source: seam.ChildResultSource{Kind: childSourceAdmission, OperationID: operation, ReceiptID: receipt, DecisionCommandID: command}}
	return source, true, nil
}
