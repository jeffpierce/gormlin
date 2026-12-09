package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"log/slog"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const workReplayResultReadPage = 64 << 10

func (s *Store) readRetainedWorkFullResult(ctx context.Context, producer *WorkProducer, expected seam.WorkDispatchCommand, operation, receipt seam.OpaqueID) (seam.Result, error) {
	var zero seam.Result
	if err := producer.validFor(s); err != nil {
		return zero, err
	}
	if expected.CommandID == "" || expected.WorkOriginID == "" || operation == "" || receipt == "" {
		return zero, workResultRefusal("identity", errors.New("exact command, origin, operation and receipt are required"))
	}
	origin, err := loadOriginForIdentity(ctx, producer.identity, expected.WorkOriginID)
	if err != nil {
		return zero, workResultRefusal("origin", err)
	}
	if origin.kind != "child" || origin.target.ConversationID == "" || origin.target.StandingAgentID == "" {
		return zero, workResultRefusal("origin", errors.New("original child identity is unavailable"))
	}
	files, err := s.archiveFiles()
	if err != nil {
		return zero, workResultRefusal("admission", err)
	}
	lookup, err := workCommandIndexFor(files).lookup(ctx, files, indexKey{id: expected.CommandID})
	if err != nil || lookup.unusable != nil {
		return zero, workResultRefusal("admission", errors.Join(err, lookup.unusable))
	}
	conversation := expected.Target.ConversationID
	if len(lookup.conversations) != 1 || lookup.conversations[0] != string(conversation) {
		return zero, workResultRefusal("admission", errors.New("exact retained admission and terminal result are unavailable or legacy"))
	}
	entry, err := s.readRetainedWorkAdmission(ctx, conversation, expected.WorkOriginID, expected.CommandID, normalizedWorkSequence(expected.Sequence))
	if err != nil || !entry.Found || entry.Legacy || entry.Result == nil || entry.Origin.Work == nil || entry.Origin.Work.OriginKind != "child" {
		return zero, workResultRefusal("admission", errors.Join(err, errors.New("exact retained admission and terminal result are unavailable or legacy")))
	}
	want, wantErr := json.Marshal(expected)
	actual, actualErr := json.Marshal(entry.Command)
	if wantErr != nil || actualErr != nil || string(want) != string(actual) || entry.Origin.Work.Producer != producer.identity || entry.Origin.Work.WorkOriginID != expected.WorkOriginID || entry.Origin.Work.OriginOperationID != origin.operationID || entry.Accepted.OperationID != operation || entry.Accepted.ReceiptID != receipt || entry.Sequence != normalizedWorkSequence(expected.Sequence) {
		return zero, admissionConflict("work_result_identity", "The retained work result belongs to a different request or producer.")
	}
	if err := producer.validator(ctx, producer.identity, expected.ProducerRevision); err != nil {
		return zero, err
	}
	scope, _, err := s.retainedDecisionScope(ctx, origin.target)
	if err != nil {
		return zero, workResultRefusal("lineage", err)
	}
	if !scope[conversation] || expected.Target.ConversationID != conversation || expected.Target.StandingAgentID != origin.target.StandingAgentID {
		return zero, workResultRefusal("lineage", errors.New("original admission is outside the committed child lineage"))
	}
	reader, err := newWorkResultTranscriptReader(files, string(conversation))
	if err != nil {
		return zero, workResultRefusal("open", err)
	}
	resultRaw, found, err := findIndexedResult(ctx, reader, string(conversation), string(operation), int64(entry.Command.Target.Generation))
	if err != nil {
		return zero, reader.refusal("indexed_result", err)
	}
	if !found || reader.pin == nil || reader.pin.line.Kind != "result" {
		return zero, reader.refusal("indexed_result", errors.New("retained terminal result disappeared"))
	}
	if int64(len(resultRaw)) > seam.MaxJournalPayload {
		return zero, reader.refusal("payload_bound", errors.New("full result exceeds the retained payload bound"))
	}
	result := seam.Result{}
	if err := json.Unmarshal(resultRaw, &result); err != nil {
		return zero, reader.refusal("decode", err)
	}
	fullLine := reader.pin.line
	if fullLine.SentKeyframe != nil {
		encoded, marshalErr := json.Marshal(fullLine.SentKeyframe)
		if marshalErr != nil || int64(len(encoded)) > seam.MaxJournalPayload {
			return zero, reader.refusal("payload_bound", errors.New("sent keyframe exceeds the retained payload bound"))
		}
	}
	if encoded, marshalErr := json.Marshal(fullLine.HostPromptAppends); marshalErr != nil || int64(len(encoded)) > seam.MaxJournalPayload {
		return zero, reader.refusal("payload_bound", errors.New("host prompt appends exceed the retained payload bound"))
	}
	result.SentKeyframe = fullLine.SentKeyframe
	result.HostPromptAppends = fullLine.HostPromptAppends
	if result.SchemaVersion != seam.SchemaResult || result.OperationID != operation || result.Causal.CommandID != expected.CommandID || result.ConversationID != conversation || result.StandingAgentID != entry.Accepted.StandingAgentID || result.MessageID != entry.Accepted.MessageID || result.MessageGeneration != entry.Accepted.MessageGeneration || result.ReceiptID != receipt || result.Outcome != entry.Result.Outcome {
		return zero, reader.refusal("identity", errors.New("full terminal identity differs from retained admission"))
	}
	if !reader.archived {
		outcome, _, hasOutcome, outcomeErr := reader.files.FindOperationOutcome(ctx, string(operation))
		if outcomeErr != nil || !hasOutcome || outcome != string(result.Outcome) {
			if outcomeErr == nil {
				outcomeErr = errors.New("indexed operation outcome differs from the full result")
			}
			return zero, reader.refusal("outcome", outcomeErr)
		}
	}
	if err = producer.validator(ctx, producer.identity, expected.ProducerRevision); err != nil {
		return zero, err
	}
	if err = producer.validFor(s); err != nil {
		return zero, err
	}
	work.mu.Lock()
	current, exists := work.origins[expected.WorkOriginID]
	if !exists || current.producer != producer.identity || current.origin.operationID != origin.operationID || current.origin.target != origin.target {
		work.mu.Unlock()
		return zero, workResultRefusal("origin_changed", errors.New("original child owner changed during inspection"))
	}
	work.mu.Unlock()
	return result, nil
}

type workResultTranscriptReader struct {
	files    *TranscriptFiles
	id       string
	archived bool
	pin      *workResultTranscriptPin
}

func newWorkResultTranscriptReader(files *TranscriptFiles, id string) (*workResultTranscriptReader, error) {
	active, _, err := files.path(id)
	if err != nil {
		return nil, err
	}
	if _, err = os.Stat(active); err == nil {
		return &workResultTranscriptReader{files: files, id: id}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	view, err := files.archiveView()
	if err != nil {
		return nil, err
	}
	return &workResultTranscriptReader{files: view, id: id, archived: true}, nil
}
func (r *workResultTranscriptReader) acquireTranscriptIndex(ctx context.Context, _ string, opts transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	pin, report, err := r.files.acquireTranscriptIndex(ctx, r.id, opts)
	if err != nil {
		return nil, report, err
	}
	rootBytes, pageReport, pageErr := pin.ReadSectionPage(ctx, transcriptIndexCommittedSection, "")
	addCommittedReport(&report, pageReport)
	var root committedIndexRoot
	if pageErr == nil {
		pageErr = json.Unmarshal(rootBytes, &root)
	}
	if pageErr == nil && root.Refusal.Cause != "" {
		pageErr = &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("committed index has a recorded refusal")}
	}
	if pageErr != nil {
		return nil, report, errors.Join(pageErr, pin.Close())
	}
	paged := &workResultTranscriptPin{transcriptIndexPin: pin}
	r.pin = paged
	return paged, report, nil
}

type workResultTranscriptPin struct {
	transcriptIndexPin
	line      transcriptFileLine
	requested int64
	read      int64
	pages     int
	readErr   error
	operation string
}

func (p *workResultTranscriptPin) ReadLine(ctx context.Context, loc transcriptIndexLocator) (transcriptFileLine, transcriptIndexReadReport, error) {
	base, ok := p.transcriptIndexPin.(*transcriptSidecarPin)
	if !ok {
		err := &transcriptIndexError{Cause: transcriptIndexUnavailable, Err: errors.New("pinned source cannot page selected result")}
		p.readErr = err
		return transcriptFileLine{}, transcriptIndexReadReport{}, err
	}
	p.requested += loc.Size
	p.operation = loc.OperationID
	var report transcriptIndexReadReport
	if loc.Size <= 0 || loc.Size > maxWorkResultLineBytes || loc.Size > int64(int(^uint(0)>>1)) {
		err := &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("selected result record exceeds its bounded materialization limit")}
		p.readErr = err
		return transcriptFileLine{}, report, err
	}
	current, found, locateReport, err := p.transcriptIndexPin.Locate(ctx, loc.EntryID)
	addCommittedReport(&report, locateReport)
	if err != nil || !found || current != loc {
		if err == nil {
			err = &transcriptIndexError{Cause: transcriptIndexSnapshotChanged, Err: errors.New("selected result locator changed")}
		}
		p.readErr = err
		return transcriptFileLine{}, report, err
	}
	raw := make([]byte, 0, int(loc.Size))
	hash := sha256.New()
	for offset := int64(0); offset < loc.Size; {
		if err := ctx.Err(); err != nil {
			p.readErr = err
			return transcriptFileLine{}, report, err
		}
		next := min(int64(workReplayResultReadPage), loc.Size-offset)
		page := make([]byte, int(next))
		n, readErr := base.file.ReadAt(page, loc.Offset+offset)
		p.read += int64(n)
		report.TranscriptBytesRead += int64(n)
		if n > 0 {
			_, _ = hash.Write(page[:n])
			raw = append(raw, page[:n]...)
			offset += int64(n)
		}
		p.pages++
		if n != len(page) || readErr != nil {
			err = &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: readErr}
			p.readErr = err
			return transcriptFileLine{}, report, err
		}
	}
	if !equalDigest(hash, loc.SHA256) {
		err := &transcriptIndexError{Cause: transcriptIndexChecksumMismatch}
		p.readErr = err
		return transcriptFileLine{}, report, err
	}
	line, err := decodeTranscriptIndexLine(loc.Binding.Identity, loc.Offset, loc.Ordinal, raw)
	if err != nil {
		p.readErr = err
		return transcriptFileLine{}, report, err
	}
	if line.Position != loc.transcriptIndexPosition {
		err := &transcriptIndexError{Cause: transcriptIndexSnapshotChanged, Err: errors.New("selected result differs from its pinned index")}
		p.readErr = err
		return transcriptFileLine{}, report, err
	}
	report.TranscriptBytesDecoded = loc.Size
	report.LinesDecoded = 1
	report.SelectedEntries = 1
	p.line = line.Line
	return line.Line, report, nil
}

const maxWorkResultLineBytes = 3*seam.MaxJournalPayload + (1 << 20)

func equalDigest(h hash.Hash, expected [sha256.Size]byte) bool {
	var actual [sha256.Size]byte
	copy(actual[:], h.Sum(nil))
	return actual == expected
}

func workResultRefusal(stage string, err error) error {
	cause := transcriptIndexEvidenceUnreadable
	var indexed *transcriptIndexError
	if errors.As(err, &indexed) {
		cause = indexed.Cause
	}
	slog.Warn("work replay full result refused", "module", string(seam.ModuleConversation), "stage", stage,
		"cause", string(cause), "requested_bytes", int64(0), "read_bytes", int64(0), "read_pages", 0,
		"effect", "full retained result was not returned")
	return &transcriptIndexError{Cause: cause, Err: fmt.Errorf("work result: %s: %w", stage, err)}
}

func (r *workResultTranscriptReader) refusal(stage string, err error) error {
	cause := transcriptIndexEvidenceUnreadable
	var indexed *transcriptIndexError
	if errors.As(err, &indexed) {
		cause = indexed.Cause
	}
	requested, read, pages := int64(0), int64(0), 0
	if r.pin != nil {
		requested, read, pages = r.pin.requested, r.pin.read, r.pin.pages
	}
	slog.Warn("work replay full result refused", "module", string(seam.ModuleConversation), "stage", stage,
		"cause", string(cause), "requested_bytes", requested, "read_bytes", read, "read_pages", pages,
		"effect", "full retained result was not returned")
	return &transcriptIndexError{Cause: cause, Err: fmt.Errorf("work result: %s: %w", stage, err)}
}

func (p *workResultTranscriptPin) Close() error {
	err := errors.Join(p.readErr, p.transcriptIndexPin.Close())
	outcome := "qualified"
	cause := ""
	if err != nil {
		outcome = "refused"
		cause = string(sidecarCause(err))
	}
	snapshot := p.Metadata()
	slog.Info("work replay full result read", "module", string(seam.ModuleConversation), "conversation_id", snapshot.Binding.Identity.ConversationID,
		"transcript_id", snapshot.Binding.Identity.TranscriptID, "operation_id", p.operation,
		"selected_record_bytes_requested", p.requested, "selected_record_bytes_read", p.read,
		"read_pages", p.pages, "page_bytes", workReplayResultReadPage, "outcome", outcome, "cause", cause)
	return err
}

var _ transcriptIndexReader = (*workResultTranscriptReader)(nil)
var _ transcriptIndexPin = (*workResultTranscriptPin)(nil)
