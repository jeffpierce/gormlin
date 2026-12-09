package conversation

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func sidecarFailure(cause transcriptIndexCause, err error) error {
	return &transcriptIndexError{Cause: cause, Err: err}
}

func sidecarCause(err error) transcriptIndexCause {
	var indexed *transcriptIndexError
	if errors.As(err, &indexed) {
		return indexed.Cause
	}
	return transcriptIndexEvidenceUnreadable
}

type transcriptSidecarFoldFactory func(base transcriptIndexPin) (transcriptIndexApplier, func() (transcriptSidecarFoldChanges, error), error)

var sidecarFlights = struct {
	sync.Mutex
	active  map[string]chan struct{}
	refused map[string]transcriptSidecarSource
}{
	active:  make(map[string]chan struct{}),
	refused: make(map[string]transcriptSidecarSource),
}

func takeSidecarFlight(ctx context.Context, key string, report *transcriptIndexReadReport) (func(), error) {
	for {
		sidecarFlights.Lock()
		flight, running := sidecarFlights.active[key]
		if !running {
			flight = make(chan struct{})
			sidecarFlights.active[key] = flight
			sidecarFlights.Unlock()
			return func() {
				sidecarFlights.Lock()
				delete(sidecarFlights.active, key)
				close(flight)
				sidecarFlights.Unlock()
			}, nil
		}
		sidecarFlights.Unlock()
		start := time.Now()
		select {
		case <-flight:
			report.RebuildWait += time.Since(start)
		case <-ctx.Done():
			report.RebuildWait += time.Since(start)
			return nil, ctx.Err()
		}
	}
}

func (f *TranscriptFiles) sidecarStateLock(id, site string, report *transcriptIndexReadReport) func() {
	start := time.Now()
	unlock := f.lockConv(id, site)
	report.StateWait += time.Since(start)
	held := time.Now()
	return func() {
		report.StateHold += time.Since(held)
		unlock()
	}
}

// openTranscriptSidecar captures and revalidates a cut before publishing it.
func (f *TranscriptFiles) openTranscriptSidecar(ctx context.Context, id string, opts transcriptIndexReadOptions, folds transcriptSidecarFoldFactory) (result transcriptIndexPin, report transcriptIndexReadReport, err error) {
	start := time.Now()
	if opts.ReadID == "" {
		opts.ReadID = string(seam.NewOpaqueID())
	}
	if opts.Site == "" {
		opts.Site = "sidecar"
	}
	r := transcriptIndexReceipt{ReadID: opts.ReadID, Caller: opts.Caller, Site: opts.Site, Reason: opts.Reason,
		ConversationID: id, SidecarVersion: transcriptSidecarVersion, Sidecar: "miss", Outcome: "refused"}
	defer func() {
		r.Elapsed = time.Since(start)
		r.transcriptIndexReadReport = report
		if err != nil && r.Cause == "" {
			r.Cause = sidecarCause(err)
		}
		if opts.Unsampled || (!opts.DeferRebuild && r.Sidecar == "rebuild") || (err != nil && !opts.DeferRebuild) {
			slog.Default().Info(transcriptIndexReadMessage, r.logArgs()...)
		} else {
			slog.Default().Debug(transcriptIndexReadMessage, r.logArgs()...)
		}
	}()

	key := filepath.Join(f.root, transcriptFileName(id))
	var release func()
	if opts.DeferRebuild {
		release, err = trySidecarFlight(key)
	} else {
		release, err = takeSidecarFlight(ctx, key, &report)
	}
	if err != nil {
		return nil, report, err
	}
	defer release()
	if err = ctx.Err(); err != nil {
		return nil, report, err
	}

	unlock := f.sidecarStateLock(id, opts.Site, &report)
	path, transcriptID, err := f.path(id)
	epoch := placementCounter(f).Load()
	unlock()
	r.TranscriptID = transcriptID
	if err != nil {
		cause := transcriptIndexEvidenceUnreadable
		if errors.Is(err, os.ErrNotExist) {
			cause = transcriptIndexMissing
		}
		return nil, report, sidecarFailure(cause, err)
	}
	file, source, err := openSidecarSource(path)
	if err != nil {
		cause := transcriptIndexEvidenceUnreadable
		if errors.Is(err, os.ErrNotExist) {
			cause = transcriptIndexMissing
		}
		return nil, report, sidecarFailure(cause, err)
	}
	r.CapturedEOF = source.size
	defer func() {
		if result == nil && file != nil {
			err = errors.Join(err, file.Close())
		}
	}()

	var m transcriptSidecarManifest
	manifestErr := readSidecarRecord(transcriptSidecarPath(path), &m, &report)
	memoryIntent, openErr := f.snapshotWriterAppendIntent(id, source, &m, manifestErr, &report)
	if openErr != nil {
		return nil, report, openErr
	}
	pin, cause, openErr := qualifySidecar(file, source, id, transcriptID, &m, manifestErr)
	verify := func(publish func() error) error {
		unlock := f.sidecarStateLock(id, opts.Site, &report)
		defer unlock()
		currentPath, _, err := f.path(id)
		if err != nil || currentPath != path {
			return sidecarFailure(transcriptIndexSnapshotChanged, err)
		}
		current, now, err := openSidecarSource(path)
		if err != nil {
			return sidecarFailure(transcriptIndexSnapshotChanged, err)
		}
		if err = current.Close(); err != nil || now != source {
			return sidecarFailure(transcriptIndexSnapshotChanged, err)
		}
		if publish != nil {
			return f.publishWriterSidecarCut(id, path, publish)
		}
		return nil
	}

	if openErr != nil {
		return nil, report, openErr
	}
	if pin != nil && opts.ForceRebuild {
		closeErr := pin.closeMetadataAndBacking(file)
		file = nil
		if closeErr != nil {
			return nil, report, closeErr
		}
		file, source, err = openSidecarSource(path)
		if err != nil {
			return nil, report, sidecarFailure(transcriptIndexSnapshotChanged, err)
		}
		r.CapturedEOF = source.size
		cause, pin = transcriptIndexVersionMismatch, nil
	}
	if pin == nil {
		r.Cause = cause
		if cause == transcriptIndexPrefixChanged && !source.gzip && manifestErr == nil && source.samePlacement(&m) && sidecarOwnersMatch(&m, id, transcriptID) {
			pin, err = recoverTranscriptSidecarWithIntent(ctx, file, source, m, memoryIntent, folds, verify, &report)
			if err != nil {
				// The receipt names why catch-up failed, not the prefix_changed
				// that sent it there.
				r.Cause = sidecarCause(err)
				return nil, report, err
			}
		}
		if pin != nil {
			r.Sidecar = "catch_up"
		} else {
			if unchangedSidecarRefusal(key, source) {
				r.Cause = transcriptIndexEvidenceUnreadable
				return nil, report, sidecarFailure(r.Cause, errors.New("unchanged transcript rebuild refusal"))
			}
			if opts.DeferRebuild {
				return nil, report, sidecarFailure(cause, nil)
			}
			r.Outcome, r.Sidecar = "started", "rebuild"
			r.Elapsed, r.transcriptIndexReadReport = time.Since(start), report
			slog.Default().Warn(transcriptSidecarRebuildMessage, r.logArgs()...)
			pin, err = rebuildTranscriptSidecar(ctx, file, source, id, transcriptID, folds, verify, &report)
			r.Outcome = "completed"
			completion := r
			completion.Elapsed, completion.transcriptIndexReadReport = time.Since(start), report
			if err != nil {
				completion.Outcome, completion.Cause = "refused", sidecarCause(err)
			} else {
				completion.CapturedEOF = pin.manifest.Snapshot.CapturedEOF
				completion.PrefixBytes = pin.manifest.Snapshot.Binding.PrefixBytes
			}
			slog.Default().Info(transcriptSidecarRebuildMessage, completion.logArgs()...)
			r.Outcome = "refused"
			recordSidecarRefusal(key, source, err)
			if err != nil {
				r.Cause = completion.Cause
				return nil, report, err
			}
		}
	} else {
		r.Sidecar = "hit"
		if err = verify(nil); err != nil {
			return nil, report, errors.Join(err, pin.closeMetadataAndBacking(file))
		}
	}
	pin.manifest.Snapshot.Binding.Identity.PlacementEpoch = epoch
	s := pin.Metadata()
	r.CapturedEOF, r.PrefixBytes = s.CapturedEOF, s.Binding.PrefixBytes
	report.TotalEntries = s.Binding.LastOrdinal
	if opts.Requirement == transcriptIndexStrict && s.Tail.Cause != "" {
		r.Cause = s.Tail.Cause
		return nil, report, errors.Join(sidecarFailure(s.Tail.Cause, nil), pin.closeMetadataAndBacking(file))
	}
	if s.Tail.Cause != "" {
		r.Cause = s.Tail.Cause
	}
	r.Outcome = "ok"
	if pin.file != file {
		if err = file.Close(); err != nil {
			file = nil
			return nil, report, errors.Join(err, pin.Close())
		}
	}
	return pin, report, nil
}

func trySidecarFlight(key string) (func(), error) {
	sidecarFlights.Lock()
	defer sidecarFlights.Unlock()
	if _, running := sidecarFlights.active[key]; running {
		return nil, sidecarFailure(transcriptIndexRebuildInProgress, nil)
	}
	flight := make(chan struct{})
	sidecarFlights.active[key] = flight
	return func() {
		sidecarFlights.Lock()
		delete(sidecarFlights.active, key)
		close(flight)
		sidecarFlights.Unlock()
	}, nil
}

func unchangedSidecarRefusal(key string, source transcriptSidecarSource) bool {
	sidecarFlights.Lock()
	defer sidecarFlights.Unlock()
	return sidecarFlights.refused[key] == source
}

type sidecarCanonicalRefusal struct{ error }

func (e *sidecarCanonicalRefusal) Unwrap() error { return e.error }

func recordSidecarRefusal(key string, source transcriptSidecarSource, err error) {
	sidecarFlights.Lock()
	defer sidecarFlights.Unlock()
	var refused *sidecarCanonicalRefusal
	if !errors.As(err, &refused) {
		delete(sidecarFlights.refused, key)
		return
	}
	if len(sidecarFlights.refused) >= 128 {
		for prior := range sidecarFlights.refused {
			delete(sidecarFlights.refused, prior)
			break
		}
	}
	sidecarFlights.refused[key] = source
}
