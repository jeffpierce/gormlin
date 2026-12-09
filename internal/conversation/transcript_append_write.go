package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"time"
)

var (
	transcriptFileWrite    = func(file *os.File, body []byte) (int, error) { return file.Write(body) }
	transcriptFileSync     = func(file *os.File) error { return file.Sync() }
	transcriptFileTruncate = func(file *os.File, size int64) error { return file.Truncate(size) }
)

var transcriptSyncBackoff = []time.Duration{time.Second, 5 * time.Second, 30 * time.Second, 2 * time.Minute}

func (w *transcriptIndexWriter) append(ctx context.Context, lines []transcriptFileLine) (retained []transcriptFileLine, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			w.entry.indexFolds = nil
		}
	}()
	next := w.pin.manifest
	next.Sections = slices.Clone(next.Sections)
	s := &next.Snapshot
	binding := &s.Binding
	digest, err := next.resumeHash(w.pin.file, &w.receipt.transcriptIndexReadReport)
	if err != nil {
		return nil, err
	}
	data, err := os.OpenFile(w.pin.data.Name(), os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	pages := transcriptSidecarPages{file: data, manifest: &next,
		report: &w.receipt.transcriptIndexReadReport, dirty: make(map[string]any)}
	c := transcriptIndexComposition{folds: w.folds, pages: &pages}
	var body []byte
	for _, line := range lines {
		raw, err := json.Marshal(line)
		if err != nil {
			return nil, errors.Join(err, data.Close())
		}
		raw = append(raw, '\n')
		complete, err := decodeTranscriptIndexLine(binding.Identity, binding.PrefixBytes, binding.LastOrdinal+1, raw)
		if err == nil {
			err = w.folds.committed.PreflightAppend(ctx, complete)
		}
		if err == nil {
			err = pages.addPosition(complete.Position)
		}
		if err == nil {
			err = c.apply(ctx, complete)
		}
		if err != nil {
			return nil, errors.Join(err, data.Close())
		}
		digest.add(raw)
		body = append(body, raw...)
		retained = append(retained, complete.Line)
		binding.PrefixBytes += int64(len(raw))
		binding.LastOrdinal++
		binding.LastEntryID = complete.Position.EntryID
	}
	err = c.finish()
	if err == nil {
		err = digest.checkpoint(&next)
	}
	if err == nil {
		err = pages.flush()
	}
	if err = errors.Join(err, data.Close()); err != nil {
		return nil, err
	}

	unlock := w.files.sidecarStateLock(w.id, w.receipt.Site, &w.receipt.transcriptIndexReadReport)
	defer unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := w.verify(); err != nil {
		w.logWrite("retry", transcriptIndexSnapshotChanged, err, w.pin.Metadata())
		return nil, err
	}
	if err := w.repairTail(); err != nil {
		return nil, err
	}
	intent, intentErr := w.prepareAppendIntent()
	if intentErr == nil {
		intentErr = intent(body)
	}
	if intentErr != nil {
		w.logWrite("intent_deferred", "sidecar_intent_failed", intentErr, w.pin.Metadata())
		// Canonical work can still proceed. Restart can verify by rebuilding
		// if the manifest and intent were unwritable.
	}
	for _, line := range retained {
		noteWorkCommandLine(w.files, w.id, line)
	}
	path := binding.Identity.Placement
	n, writeErr, syncErr, rollbackErr := writeTranscriptBytes(path, &w.pin.manifest, body)
	if writeErr != nil {
		if rollbackErr != nil && n > 0 && n <= len(body) && intent != nil {
			if err := intent(body[:n]); err != nil {
				w.logWrite("intent_deferred", "short_write_intent_failed", err, w.pin.Metadata())
			}
		}
		w.reconcileWriteFailure(n, writeErr, syncErr, rollbackErr)
		return nil, &TranscriptAppendError{w.id, lines[0].EntryID, n != 0 && rollbackErr != nil,
			errors.Join(writeErr, syncErr, rollbackErr)}
	}

	s.CapturedEOF, s.Tail = binding.PrefixBytes, transcriptIndexTail{}
	binding.Revision++
	if syncErr == nil {
		s.DurableBytes = binding.PrefixBytes
	}
	if err := w.publishLive(&next); err != nil {
		w.logWrite("publication_deferred", "live_metadata_unavailable", err, *s)
		w.invalidateLegacy()
		return nil, &TranscriptAppendError{w.id, lines[0].EntryID, true, err}
	}
	w.entry.indexFolds, w.entry.indexFoldCut = w.folds, w.pin.Metadata().Binding
	w.updateLegacy(retained, s.CapturedEOF)
	if syncErr == nil {
		syncErr = saveWriterSidecar(w.entry.indexLive)
		if syncErr != nil {
			w.logWrite("durable_publication_deferred", "sidecar_save_failed", syncErr, w.pin.Metadata())
		}
	} else {
		w.logWrite("durable_publication_deferred", "transcript_sync_failed", syncErr, w.pin.Metadata())
	}
	if syncErr != nil {
		w.files.retryTranscriptSync(w.id, path)
	} else {
		w.logWrite("published", "", nil, w.pin.Metadata())
	}
	return retained, nil
}

func writeTranscriptBytes(path string, cut *transcriptSidecarManifest, body []byte) (n int, writeErr, syncErr, rollbackErr error) {
	file, err := openTranscriptSyncFile(path)
	if err != nil {
		return 0, err, nil, nil
	}
	source, err := observeSidecarFile(path, file, false)
	if err != nil || !source.matches(cut) {
		return 0, errors.Join(sidecarFailure(transcriptIndexSnapshotChanged, err), file.Close()), nil, nil
	}
	before := cut.Snapshot.Binding.PrefixBytes
	if _, err := file.Seek(before, io.SeekStart); err != nil {
		return 0, errors.Join(err, file.Close()), nil, nil
	}
	n, writeErr = transcriptFileWrite(file, body)
	if writeErr == nil && n != len(body) {
		writeErr = io.ErrShortWrite
	}
	if writeErr != nil && n != 0 {
		rollbackErr = transcriptFileTruncate(file, before)
	}
	if writeErr == nil || n != 0 && rollbackErr == nil {
		syncErr = transcriptFileSync(file)
	}
	syncErr = errors.Join(syncErr, file.Close())
	return
}

func (w *transcriptIndexWriter) reconcileWriteFailure(n int, writeErr, syncErr, rollbackErr error) {
	m := w.pin.manifest
	cause := transcriptIndexCause("canonical_write_failed")
	switch {
	case rollbackErr != nil:
		w.invalidateLegacy()
		w.entry.indexLive = nil
		cause = "rollback_failed"
	case n != 0:
		cause = "write_rolled_back"
		if syncErr == nil {
			m.Snapshot.DurableBytes = m.Snapshot.Binding.PrefixBytes
		}
		if err := w.publishLive(&m); err != nil {
			w.invalidateLegacy()
			w.entry.indexLive = nil
			rollbackErr = err
		} else if syncErr == nil {
			syncErr = saveWriterSidecar(w.entry.indexLive)
		}
		if syncErr != nil {
			w.files.retryTranscriptSync(w.id, m.Snapshot.Binding.Identity.Placement)
		}
	}
	w.logWrite("refused", cause, errors.Join(writeErr, syncErr, rollbackErr), m.Snapshot)
}

func (w *transcriptIndexWriter) repairTail() error {
	old := w.pin.Metadata()
	if old.Tail.Cause == "" {
		return nil
	}
	m := w.pin.manifest
	path := old.Binding.Identity.Placement
	file, err := openTranscriptSyncFile(path)
	if err != nil {
		return err
	}
	truncateErr := transcriptFileTruncate(file, old.Tail.Start)
	var syncErr error
	if truncateErr == nil {
		syncErr = transcriptFileSync(file)
	}
	err = errors.Join(truncateErr, syncErr, file.Close())
	if err == nil {
		m.Snapshot.CapturedEOF, m.Snapshot.Tail = old.Tail.Start, transcriptIndexTail{}
		m.Snapshot.DurableBytes = old.Tail.Start
		err = w.publishLive(&m)
		if err == nil {
			if saveErr := saveWriterSidecar(w.entry.indexLive); saveErr != nil {
				w.logWrite("durable_publication_deferred", "sidecar_save_failed", saveErr, m.Snapshot)
				w.files.retryTranscriptSync(w.id, path)
			}
			if legacy := w.files.openState(w.id); legacy != nil {
				legacy.tailUncertain = false
			}
		}
	}
	if err != nil {
		w.invalidateLegacy()
		w.entry.indexLive = nil
		w.logWrite("refused", "torn_tail_repair_failed", err, old)
		return sidecarFailure(transcriptIndexTailIncomplete, err)
	}
	w.logWrite("repaired", transcriptIndexTailIncomplete, nil, m.Snapshot)
	return nil
}

func (w *transcriptIndexWriter) invalidateLegacy() {
	if state := w.files.openState(w.id); state != nil {
		state.tailUncertain = true
		w.files.dropOpenIf(w.id, state)
	}
}

func (w *transcriptIndexWriter) updateLegacy(lines []transcriptFileLine, eof int64) {
	if state := w.files.openState(w.id); state != nil {
		for _, line := range lines {
			state.byID[line.EntryID] = line
			state.ordered = append(state.ordered, line)
		}
		state.tailUncertain = false
		if state.committed != nil {
			state.committedOf(w.id)
		}
		w.files.noteCachedSize(w.id, state, eof)
	}
}

func (w *transcriptIndexWriter) logWrite(outcome string, cause transcriptIndexCause, err error, cut transcriptIndexSnapshot) {
	r := w.receipt
	r.Outcome, r.Cause = outcome, cause
	r.TranscriptID = cut.Binding.Identity.TranscriptID
	r.CapturedEOF, r.PrefixBytes = cut.CapturedEOF, cut.Binding.PrefixBytes
	r.TotalEntries = cut.Binding.LastOrdinal
	args := append(r.logArgs(), "durable_bytes", cut.DurableBytes, "entry_id", cut.Binding.LastEntryID)
	if err != nil {
		// Errors from folds/decoders are reported by code, without payload.
		slog.Warn("conversation transcript append publication", args...)
	} else {
		slog.Debug("conversation transcript append publication", args...)
	}
}

func transcriptErrText(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprint(err)
}
