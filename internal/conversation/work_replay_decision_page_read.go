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

func (s *Store) scanDecisionPageConversation(ctx context.Context, conversation, origin seam.OpaqueID, producer seam.WorkProducerIdentity, inScope bool, out *workReplayDecisionPage, visit func(seam.ChildOutcomeSource) error) error {
	files, err := s.archiveFiles()
	if err != nil {
		return err
	}
	return readDecisionPageIndex(ctx, files, s, conversation, origin, producer, inScope, out, visit)
}

// readDecisionPageIndex selects only the origin's evidence postings from a
// strict pin. Decision values are size-bounded and their line locators are
// checked again before decoding.
func readDecisionPageIndex(ctx context.Context, reader transcriptIndexReader, store *Store, conversation, origin seam.OpaqueID, producer seam.WorkProducerIdentity, inScope bool, out *workReplayDecisionPage, visit func(seam.ChildOutcomeSource) error) (err error) {
	started := time.Now()
	var read *transcriptEvidenceRead
	var pageCut int64
	defer func() {
		var cause transcriptIndexCause
		if err != nil {
			cause = transcriptIndexEvidenceUnreadable
			var typed *transcriptIndexError
			if errors.As(err, &typed) {
				cause = typed.Cause
			}
		}
		level := slog.LevelDebug
		outcome := "qualified"
		if err != nil {
			level, outcome = slog.LevelWarn, "refused"
		}
		var bytesRead int64
		var selected int
		if read != nil {
			bytesRead = read.receipt.TranscriptBytesRead
			selected = read.receipt.SelectedEntries
		}
		slog.Default().Log(ctx, level, "conversation work replay decision page",
			"module", string(seam.ModuleConversation), "conversation_id", conversation,
			"work_origin_id", origin, "page_cut", pageCut, "bytes_read", bytesRead,
			"selected_entries", selected, "elapsed_ms", time.Since(started).Milliseconds(),
			"outcome", outcome, "typed_refusal", string(cause))
	}()
	if !boundedIdentity(string(origin), 512) || !validProducerIdentity(producer) || out == nil || visit == nil {
		return fmt.Errorf("work replay: invalid decision page scope")
	}
	return readTranscriptEvidence(ctx, reader, string(conversation), "work_replay_decision_page", transcriptIndexStrict, func(current *transcriptEvidenceRead) error {
		read = current
		snapshot := current.pin.Metadata()
		pageCut = snapshot.CapturedEOF

		// Validate the checkpointed evidence section root before trusting any
		// postings. Posting pages themselves are read and checked by Iterate.
		root, report, err := current.pin.ReadSectionPage(ctx, transcriptIndexEvidenceSection, "")
		current.add(report)
		var sections map[string]json.RawMessage
		if err != nil {
			return err
		}
		if len(root) == 0 || json.Unmarshal(root, &sections) != nil || sections == nil {
			return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("invalid evidence section root")}
		}

		if inScope {
			if err := current.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceUnknownOrigin}, func(loc transcriptIndexLocator) (bool, error) {
				line, err := readDecisionPostingLine(ctx, current, loc)
				if err != nil {
					return false, err
				}
				if line.Kind == "admission" && (line.Origin == nil || line.Origin.Kind == "work" && (line.Origin.Work == nil || line.Origin.Work.WorkOriginID == "")) {
					out.AdmissionUnknown = true
				}
				return true, nil
			}); err != nil {
				return err
			}
		}

		return current.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceWorkOrigin(origin)}, func(loc transcriptIndexLocator) (bool, error) {
			line, err := readDecisionPostingLine(ctx, current, loc)
			if err != nil {
				return false, err
			}
			switch {
			case line.Kind == "admission":
				if line.Origin == nil || line.Origin.Work == nil || line.Origin.Work.WorkOriginID != origin {
					return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("work-origin posting points to another admission")}
				}
				if !inScope {
					return false, fmt.Errorf("work replay: retained child admission is outside its successor chain")
				}
				if line.WorkReplay == nil {
					out.AdmissionUnknown = true
					return true, nil
				}
				if err := validateWorkReplayLine(line); err != nil {
					return false, err
				}
				if line.Origin.Work.Producer != producer {
					return false, fmt.Errorf("work replay: retained admission producer differs")
				}
				if store == nil {
					return false, fmt.Errorf("work replay: admission qualification is unavailable")
				}
				qualified, err := store.scanRetainedWorkCommand(ctx, line.WorkReplay.Command.CommandID)
				if err != nil {
					return false, err
				}
				if !qualified.Found || qualified.Admission == nil || qualified.Decision != nil || qualified.ConversationID != conversation ||
					qualified.Admission.Origin.Work == nil || qualified.Admission.Origin.Work.WorkOriginID != origin || qualified.Admission.Origin.Work.Producer != producer {
					return false, fmt.Errorf("work replay: retained admission is ambiguous")
				}
				if qualified.Admission.Legacy {
					out.AdmissionUnknown = true
					return true, nil
				}
				out.HasAdmission = true
				out.HasFinishedAdmission = out.HasFinishedAdmission || qualified.Admission.Result != nil
				out.HasUnfinishedAdmission = out.HasUnfinishedAdmission || qualified.Admission.Result == nil
				return true, nil

			case line.Kind == factKinds && line.Fact == workDecisionFact:
				source, found, err := readIndexedWorkDecisionSummary(line, string(conversation), origin, producer)
				if err != nil || !found {
					return false, err
				}
				if !inScope {
					return false, fmt.Errorf("work replay: retained child decision is outside its successor chain")
				}
				return true, visit(source)

			default:
				return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("work-origin posting points to unrelated evidence")}
			}
		})
	})
}

func readDecisionPostingLine(ctx context.Context, read *transcriptEvidenceRead, loc transcriptIndexLocator) (transcriptFileLine, error) {
	found, ok, report, err := read.pin.Locate(ctx, loc.EntryID)
	read.add(report)
	if err != nil {
		return transcriptFileLine{}, err
	}
	if !ok || found != loc {
		return transcriptFileLine{}, &transcriptIndexError{Cause: transcriptIndexSnapshotChanged, Err: errors.New("posting locator changed within pinned cut")}
	}
	return read.line(ctx, found)
}

// readIndexedWorkDecisionSummary decodes only a capped decision payload from
// a locator verified by the pin. It returns the same source identity as the
// legacy summary reader.
func readIndexedWorkDecisionSummary(line transcriptFileLine, conversation string, origin seam.OpaqueID, producer seam.WorkProducerIdentity) (source seam.ChildOutcomeSource, found bool, err error) {
	if line.Kind != factKinds || line.Fact != workDecisionFact || len(line.Value) == 0 || len(line.Value) > maxReplayDecisionBytes {
		return source, false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("invalid retained decision field")}
	}
	var saved workReplayDecision
	if err := json.Unmarshal(line.Value, &saved); err != nil {
		return source, false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
	}
	d := saved.Decision
	cmd, observation := d.Command, d.Observation
	if saved.Version != 1 || !validProducerIdentity(saved.Producer) ||
		!boundedIdentity(string(d.WorkOriginID), 512) || d.WorkOriginID != cmd.WorkOriginID ||
		!boundedIdentity(string(cmd.CommandID), 512) || !boundedIdentity(string(d.ReceiptID), 512) ||
		!boundedIdentity(string(observation.OperationID), 512) {
		return source, false, fmt.Errorf("work replay: incomplete decision source identity")
	}
	if d.WorkOriginID != origin {
		return source, false, nil
	}
	if saved.Producer != producer {
		return source, false, fmt.Errorf("work replay: retained decision producer differs")
	}
	if line.EntryID != workDecisionEntryID(conversation, cmd.CommandID) {
		return source, false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("decision entry identity differs")}
	}
	source = seam.ChildOutcomeSource{
		Key: childSourceAdmission + ":" + string(d.ReceiptID),
		Source: seam.ChildResultSource{
			Kind: childSourceAdmission, OperationID: observation.OperationID,
			ReceiptID: d.ReceiptID, DecisionCommandID: cmd.CommandID,
		},
	}
	return source, true, nil
}
