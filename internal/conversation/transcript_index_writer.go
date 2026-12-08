package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"
)

type transcriptWriterKey struct{}

type transcriptIndexWriter struct {
	files   *TranscriptFiles
	id      string
	entry   *convLockEntry
	pin     *transcriptSidecarPin
	folds   *transcriptIndexFolds
	receipt transcriptIndexReceipt
	start   time.Time
}

func (f *TranscriptFiles) prepareTranscriptWriter(ctx context.Context, id, site string, create bool) (*transcriptIndexWriter, error) {
	entry := f.convEntry(id)
	start := time.Now()
	entry.indexWriter.Lock()
	w := &transcriptIndexWriter{files: f, id: id, entry: entry, start: start, receipt: transcriptIndexReceipt{
		ReadID: newUUID(), ConversationID: id, Caller: site, Site: site, Reason: "writer_readiness",
		SidecarVersion: transcriptSidecarVersion, Sidecar: "indexed",
	}}
	err := w.prepare(ctx, create)
	if err != nil {
		w.close(err)
		return nil, err
	}
	return w, nil
}

func (w *transcriptIndexWriter) prepare(ctx context.Context, create bool) error {
	opts := transcriptIndexReadOptions{Caller: w.receipt.Caller, Site: w.receipt.Site, Reason: w.receipt.Reason,
		ReadID: w.receipt.ReadID, Requirement: transcriptIndexTolerant}
	for range maxPinAttempts {
		pin, report, err := w.files.acquireTranscriptIndex(ctx, w.id, opts)
		addCommittedReport(&w.receipt.transcriptIndexReadReport, report)
		switch {
		case sidecarCause(err) == transcriptIndexMissing && create && !w.files.quiet:
			if err := w.create(ctx); err != nil {
				return err
			}
			create = false
			continue
		case sidecarCause(err) == transcriptIndexSnapshotChanged:
			continue
		case err != nil:
			return err
		}
		w.pin = pin.(*transcriptSidecarPin)
		cut := pin.Metadata().Binding
		if cut.Identity.Representation != "plain" || w.files.quiet {
			return sidecarFailure(transcriptIndexUnavailable, errors.New("append requires active plain transcript"))
		}
		if w.entry.indexFolds == nil || w.entry.indexFoldCut != cut {
			w.folds, err = restoreTranscriptIndexFolds(ctx, w.id, pin, &w.receipt.transcriptIndexReadReport)
			if err != nil {
				return err
			}
			w.entry.indexFolds, w.entry.indexFoldCut = w.folds, cut
		} else {
			w.folds = w.entry.indexFolds
		}
		return nil
	}
	return sidecarFailure(transcriptIndexSnapshotChanged, nil)
}

func (w *transcriptIndexWriter) create(ctx context.Context) error {
	unlock := w.files.sidecarStateLock(w.id, w.receipt.Site, &w.receipt.transcriptIndexReadReport)
	defer unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	path, _, err := w.files.path(w.id)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	// Keep a live compatibility state only when its complete contents are
	// already known. Legacy readers can still populate their own cold cache.
	if w.files.openState(w.id) == nil {
		w.files.putOpen(w.id, &transcriptFileState{byID: make(map[string]transcriptFileLine), committed: newCommittedFold(w.id)}, 0)
	}
	return nil
}

func (w *transcriptIndexWriter) close(cause error) {
	if w.pin != nil {
		cut := w.pin.Metadata()
		w.receipt.TranscriptID = cut.Binding.Identity.TranscriptID
		w.receipt.CapturedEOF, w.receipt.PrefixBytes = cut.CapturedEOF, cut.Binding.PrefixBytes
		w.receipt.TotalEntries = cut.Binding.LastOrdinal
		if err := w.pin.Close(); err != nil {
			slog.Warn(transcriptIndexReadMessage, append(w.receipt.logArgs(), "close_cause", "close_failed")...)
		}
	}
	w.entry.indexWriter.Unlock()
	w.receipt.Elapsed, w.receipt.Outcome = time.Since(w.start), "ok"
	if cause != nil {
		w.receipt.Outcome, w.receipt.Cause = "refused", sidecarCause(cause)
	}
	slog.Debug(transcriptIndexReadMessage, w.receipt.logArgs()...)
}

func (w *transcriptIndexWriter) verify() error {
	m := &w.pin.manifest
	id := m.Snapshot.Binding.Identity
	path, _, err := w.files.path(w.id)
	if err != nil || path != id.Placement || placementCounter(w.files).Load() != id.PlacementEpoch {
		return sidecarFailure(transcriptIndexSnapshotChanged, err)
	}
	file, source, err := openSidecarSource(path)
	if err != nil {
		return sidecarFailure(transcriptIndexSnapshotChanged, err)
	}
	if err = file.Close(); err != nil || !source.matches(m) {
		return sidecarFailure(transcriptIndexSnapshotChanged, err)
	}
	return nil
}

func (f *TranscriptFiles) admitCommitWriter(ctx context.Context, id string) (*transcriptIndexWriter, func(), error) {
	for range maxPinAttempts {
		w, err := f.prepareTranscriptWriter(ctx, id, "commit_pair", false)
		if err != nil {
			return nil, nil, err
		}
		waited := time.Now()
		release := f.lockCommit(id, "commit_pair")
		held := time.Now()
		w.receipt.CommitWait += held.Sub(waited)
		unlock := func() {
			w.receipt.CommitHold += time.Since(held)
			release()
		}
		done := f.sidecarStateLock(id, "commit_pair", &w.receipt.transcriptIndexReadReport)
		err = w.verify()
		done()
		if err == nil {
			return w, unlock, nil
		}
		unlock()
		w.close(err)
		if sidecarCause(err) != transcriptIndexSnapshotChanged {
			return nil, nil, err
		}
	}
	return nil, nil, sidecarFailure(transcriptIndexSnapshotChanged, nil)
}

func (w *transcriptIndexWriter) lookup(ctx context.Context, id string) (transcriptFileLine, bool, error) {
	loc, found, report, err := w.pin.Locate(ctx, id)
	addCommittedReport(&w.receipt.transcriptIndexReadReport, report)
	if err != nil || !found {
		return transcriptFileLine{}, found, err
	}
	line, report, err := w.pin.ReadLine(ctx, loc)
	addCommittedReport(&w.receipt.transcriptIndexReadReport, report)
	w.receipt.SelectedEntries++
	return line, true, err
}

func (w *transcriptIndexWriter) checkResult(ctx context.Context, line transcriptFileLine) error {
	report, err := w.pin.Iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByOperation, Key: line.OperationID},
		func(loc transcriptIndexLocator) (bool, error) {
			if loc.Kind == "result" {
				return false, fmt.Errorf("operation %s already has terminal result %s", line.OperationID, loc.EntryID)
			}
			return true, nil
		})
	addCommittedReport(&w.receipt.transcriptIndexReadReport, report)
	return err
}

func (w *transcriptIndexWriter) line(ctx context.Context, line transcriptFileLine) (transcriptFileLine, error) {
	cut := w.pin.Metadata()
	id := cut.Binding.Identity
	line.Version, line.TranscriptID, line.ConversationID = transcriptFileVersion, id.TranscriptID, id.ConversationID
	if line.Kind == "message" && line.OperationID != "" {
		legacy := messageEntryID(w.id, line.ConversationGeneration, line.Role)
		loc, found, report, err := w.pin.Locate(ctx, legacy)
		addCommittedReport(&w.receipt.transcriptIndexReadReport, report)
		if err != nil {
			return transcriptFileLine{}, err
		}
		if found && loc.OperationID == line.OperationID {
			line.EntryID = legacy
		}
	}
	if err := validateTranscriptLine(line, w.id, line.TranscriptID); err != nil {
		return transcriptFileLine{}, err
	}
	if isWorkReplayAppend(line) {
		if cut.Tail.Cause != "" {
			return transcriptFileLine{}, sidecarFailure(cut.Tail.Cause, errors.New("work replay: destination transcript has an incomplete final line"))
		}
		if cut.CapturedEOF == 0 {
			return transcriptFileLine{}, errors.New("work replay: destination transcript is empty")
		}
	}
	prior, found, err := w.lookup(ctx, line.EntryID)
	if err != nil {
		return transcriptFileLine{}, err
	}
	if found {
		if !sameTranscriptLine(prior, line) {
			return transcriptFileLine{}, fmt.Errorf("conversation transcript entry %s conflicts with retained payload", line.EntryID)
		}
		unlock := w.files.sidecarStateLock(w.id, w.receipt.Site, &w.receipt.transcriptIndexReadReport)
		defer unlock()
		return prior, w.verify()
	}
	if line.Kind == "result" {
		if err := w.checkResult(ctx, line); err != nil {
			return transcriptFileLine{}, err
		}
	}
	retained, err := w.append(ctx, []transcriptFileLine{line})
	if err != nil {
		return transcriptFileLine{}, err
	}
	return retained[0], nil
}

func isWorkReplayAppend(line transcriptFileLine) bool {
	return line.WorkReplay != nil || (line.Kind == factKinds && line.Fact == workDecisionFact)
}

func (f *TranscriptFiles) appendIndexedLine(ctx context.Context, id string, line transcriptFileLine) (retained transcriptFileLine, err error) {
	if w, _ := ctx.Value(transcriptWriterKey{}).(*transcriptIndexWriter); w != nil && w.files == f && w.id == id {
		return w.line(ctx, line)
	}
	for range maxPinAttempts {
		w, err := f.prepareTranscriptWriter(ctx, id, "append", !isWorkReplayAppend(line))
		if err != nil {
			return retained, err
		}
		retained, err = w.line(ctx, line)
		w.close(err)
		if sidecarCause(err) != transcriptIndexSnapshotChanged {
			return retained, err
		}
	}
	return retained, sidecarFailure(transcriptIndexSnapshotChanged, nil)
}
