package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The writer publishes these postings with each canonical line. Evidence
// readers use them directly; strict readers refuse an unqualified cut.
const transcriptEvidenceIndexReady = true

type transcriptEvidenceSelectors struct {
	Command string
	Keys    []string
}

const (
	evidenceBadAcceptedIdentity = "admission-identity-invalid"
	evidenceBadGoalMarker       = "goal-start-invalid"
	evidenceUnknownOrigin       = "admission-origin-unknown"
	evidenceBadCommand          = "work-command-unreadable"
	evidenceBadWork             = "work-admission-conflict"
)

func evidenceGoalToken(token seam.OpaqueID) string  { return "goal-start:" + string(token) }
func evidenceWorkOrigin(workOriginID string) string { return "work-origin:" + workOriginID }

// transcriptEvidenceForLine feeds the evidence and shared command
// postings. The writer appends the ordinal to every named posting, even when
// a key already exists. Errors are indexed at their physical position.
func transcriptEvidenceForLine(line transcriptFileLine) transcriptEvidenceSelectors {
	var out transcriptEvidenceSelectors
	switch {
	case line.Kind == "admission":
		if !evidenceAcceptedIdentityValid(line) {
			out.Keys = append(out.Keys, evidenceBadAcceptedIdentity)
		}
		if command, err := admissionCommandID(line.Accepted); err != nil || command == "" {
			out.Keys = append(out.Keys, evidenceBadCommand)
		} else {
			out.Command = string(command)
		}
		if line.Origin == nil || (line.Origin.Kind == "work" && (line.Origin.Work == nil || line.Origin.Work.WorkOriginID == "")) {
			out.Keys = append(out.Keys, evidenceUnknownOrigin)
		}
		if line.Origin != nil && line.Origin.Work != nil && line.Origin.Work.WorkOriginID != "" {
			out.Keys = append(out.Keys, evidenceWorkOrigin(string(line.Origin.Work.WorkOriginID)))
		}
		if line.WorkReplay != nil {
			work := line.WorkReplay
			if work.Version != 1 || work.Sequence != normalizedWorkSequence(work.Command.Sequence) ||
				string(work.Command.CommandID) != out.Command || line.Origin == nil || line.Origin.Kind != "work" ||
				line.Origin.Work == nil || work.Command.WorkOriginID != line.Origin.Work.WorkOriginID {
				out.Keys = append(out.Keys, evidenceBadWork)
			}
		}
	case line.Kind == factKinds && line.Fact == factGoalAcceptedWorkStart:
		var start goalAcceptedWorkStart
		if json.Unmarshal(line.Value, &start) != nil {
			out.Keys = append(out.Keys, evidenceBadGoalMarker)
		} else if start.Token != "" {
			out.Keys = append(out.Keys, evidenceGoalToken(start.Token))
		}
	case line.Kind == factKinds && line.Fact == workDecisionFact:
		command, err := decisionCommandID(line.Value)
		if err != nil || command == "" {
			out.Keys = append(out.Keys, evidenceBadCommand)
		} else {
			out.Command = string(command)
		}
		var decision workReplayDecision
		if json.Unmarshal(line.Value, &decision) == nil && validateWorkReplayDecision(line.ConversationID, decision) == nil {
			out.Keys = append(out.Keys, evidenceWorkOrigin(string(decision.Decision.WorkOriginID)))
		}
	}
	return out
}

type transcriptEvidenceRead struct {
	pin     transcriptIndexPin
	receipt transcriptIndexReceipt
}

func readTranscriptEvidence(ctx context.Context, reader transcriptIndexReader, conversation, site string, requirement transcriptIndexRequirement, visit func(*transcriptEvidenceRead) error) (err error) {
	start := time.Now()
	opts := transcriptIndexReadOptions{Caller: site, Site: site, Reason: "evidence", Requirement: requirement, ReadID: string(seam.NewOpaqueID())}
	read := transcriptEvidenceRead{receipt: transcriptIndexReceipt{
		Caller: opts.Caller, Site: opts.Site, Reason: opts.Reason, ReadID: opts.ReadID,
		ConversationID: conversation, Sidecar: "unreported",
	}}
	defer func() {
		r := &read.receipt
		r.Elapsed = time.Since(start)
		if r.Outcome == "" {
			r.Outcome = "qualified"
		}
		if err != nil {
			r.Outcome = "refused"
			r.Cause = transcriptIndexEvidenceUnreadable
			var typed *transcriptIndexError
			if errors.As(err, &typed) {
				r.Cause = typed.Cause
			}
		}
		if err != nil {
			slog.WarnContext(ctx, transcriptIndexReadMessage, r.logArgs()...)
			return
		}
		slog.DebugContext(ctx, transcriptIndexReadMessage, r.logArgs()...)
	}()
	pin, report, err := reader.acquireTranscriptIndex(ctx, conversation, opts)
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
	r := &read.receipt
	r.TranscriptID = snapshot.Binding.Identity.TranscriptID
	r.SidecarVersion, r.CapturedEOF, r.PrefixBytes = snapshot.SidecarVersion, snapshot.CapturedEOF, snapshot.Binding.PrefixBytes
	r.TotalEntries = snapshot.Binding.LastOrdinal
	if requirement == transcriptIndexStrict {
		if snapshot.Tail.Cause != "" {
			return &transcriptIndexError{Cause: snapshot.Tail.Cause}
		}
		if snapshot.CapturedEOF != snapshot.Binding.PrefixBytes {
			return &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
		}
	}
	return visit(&read)
}

func (r *transcriptEvidenceRead) add(report transcriptIndexReadReport) {
	r.receipt.TranscriptBytesRead += report.TranscriptBytesRead
	r.receipt.TranscriptBytesDecoded += report.TranscriptBytesDecoded
	r.receipt.LinesDecoded += report.LinesDecoded
	r.receipt.MetadataBytesRead += report.MetadataBytesRead
	r.receipt.AnchorBytes += report.AnchorBytes
	r.receipt.SuffixBytes += report.SuffixBytes
	r.receipt.CompressedBytesRead += report.CompressedBytesRead
	r.receipt.ExpandedBytes += report.ExpandedBytes
	r.receipt.StateWait += report.StateWait
	r.receipt.StateHold += report.StateHold
	r.receipt.CommitWait += report.CommitWait
	r.receipt.CommitHold += report.CommitHold
	r.receipt.RebuildWait += report.RebuildWait
}

func (r *transcriptEvidenceRead) line(ctx context.Context, loc transcriptIndexLocator) (transcriptFileLine, error) {
	line, report, err := r.pin.ReadLine(ctx, loc)
	r.add(report)
	return line, err
}

func (r *transcriptEvidenceRead) locate(ctx context.Context, entryID string) (transcriptIndexLocator, bool, error) {
	loc, found, report, err := r.pin.Locate(ctx, entryID)
	r.add(report)
	if found {
		r.receipt.SelectedEntries++
	}
	return loc, found, err
}

func (r *transcriptEvidenceRead) iterate(ctx context.Context, query transcriptIndexQuery, visit func(transcriptIndexLocator) (bool, error)) error {
	report, err := r.pin.Iterate(ctx, query, func(loc transcriptIndexLocator) (bool, error) {
		r.receipt.SelectedEntries++
		return visit(loc)
	})
	r.add(report)
	return err
}

// ordered merges distinct postings without coalescing different physical
// entries that share a logical identity. No transcript bodies are retained.
func (r *transcriptEvidenceRead) ordered(ctx context.Context, queries ...transcriptIndexQuery) ([]transcriptIndexLocator, error) {
	var refs []transcriptIndexLocator
	seen := map[int]bool{}
	for _, query := range queries {
		err := r.iterate(ctx, query, func(loc transcriptIndexLocator) (bool, error) {
			if !seen[loc.Ordinal] {
				refs = append(refs, loc)
				seen[loc.Ordinal] = true
			} else {
				r.receipt.SelectedEntries--
			}
			return true, nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Ordinal < refs[j].Ordinal })
	return refs, nil
}

func readGoalAdmissionEvidence(ctx context.Context, reader transcriptIndexReader, conversation string, roots bool, token seam.OpaqueID, visit func(transcriptFileLine, func() (bool, error)) error) error {
	return readTranscriptEvidence(ctx, reader, conversation, "goal_strict_coverage", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		invalid := map[int]bool{}
		if err := read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceBadAcceptedIdentity}, func(loc transcriptIndexLocator) (bool, error) {
			read.receipt.SelectedEntries-- // Account for this ordinal when visiting its admission.
			invalid[loc.Ordinal] = true
			return true, nil
		}); err != nil {
			return err
		}
		admissions := transcriptIndexQuery{Posting: transcriptIndexByKind, Key: "admission"}
		replay := func(loc transcriptIndexLocator) (bool, error) {
			line := transcriptFileLine{Kind: loc.Kind, OperationID: loc.OperationID, ConversationGeneration: loc.Generation}
			if loc.Kind != "admission" {
				var err error
				line, err = read.line(ctx, loc)
				if err != nil {
					return false, err
				}
			}
			err := visit(line, func() (bool, error) { return !invalid[loc.Ordinal], nil })
			return err == nil, err
		}
		if !roots && token == "" {
			return read.iterate(ctx, admissions, replay)
		}
		queries := []transcriptIndexQuery{admissions}
		if roots {
			queries = append(queries, transcriptIndexQuery{Posting: transcriptIndexByFact, Key: factRoot})
		}
		if token != "" {
			queries = append(queries,
				transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceGoalToken(token)},
				transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceBadGoalMarker})
		}
		refs, err := read.ordered(ctx, queries...)
		if err != nil {
			return err
		}
		for _, loc := range refs {
			if _, err := replay(loc); err != nil {
				return err
			}
		}
		return nil
	})
}

func evidenceAcceptedIdentityValid(line transcriptFileLine) bool {
	var identity struct {
		OperationID    string `json:"operation_id"`
		ConversationID string `json:"conversation_id"`
	}
	return json.Unmarshal(line.Accepted, &identity) == nil &&
		identity.OperationID == line.OperationID && identity.ConversationID == line.ConversationID
}
