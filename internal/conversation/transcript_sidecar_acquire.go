package conversation

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"strings"
)

func observeSidecarFile(path string, file *os.File, gz bool) (transcriptSidecarSource, error) {
	info, err := file.Stat()
	if err != nil {
		return transcriptSidecarSource{}, err
	}
	if !info.Mode().IsRegular() {
		return transcriptSidecarSource{}, errors.New("transcript backing is not a regular file")
	}
	id, stamp, err := transcriptSidecarFileID(file, info)
	return transcriptSidecarSource{path: path, fileID: id, stamp: stamp, size: info.Size(), gzip: gz}, err
}

func openSidecarSource(path string) (*os.File, transcriptSidecarSource, error) {
	file, err := openTranscriptScanFile(path)
	gz := false
	if errors.Is(err, os.ErrNotExist) {
		gz = true
		file, err = openTranscriptScanFile(path + gzSuffix)
	}
	if err != nil {
		return nil, transcriptSidecarSource{}, err
	}
	source, err := observeSidecarFile(path, file, gz)
	if err != nil {
		return nil, source, errors.Join(err, file.Close())
	}
	return file, source, nil
}

type transcriptSidecarComposition struct {
	transcriptIndexComposition
	report transcriptIndexReadReport
}

func (c *transcriptSidecarComposition) Apply(ctx context.Context, line transcriptIndexCompleteLine) error {
	return c.apply(ctx, line)
}

func (c *transcriptSidecarComposition) PreflightAppend(ctx context.Context, line transcriptIndexCompleteLine) error {
	return c.folds.committed.PreflightAppend(ctx, line)
}

func composeTranscriptSidecar(ctx context.Context, id string) transcriptSidecarFoldFactory {
	return func(pin transcriptIndexPin) (transcriptIndexApplier, func() (transcriptSidecarFoldChanges, error), error) {
		c := &transcriptSidecarComposition{}
		folds, err := restoreTranscriptIndexFolds(ctx, id, pin, &c.report)
		if err != nil {
			return nil, nil, err
		}
		c.folds, c.initial = folds, pin == nil
		return c, func() (transcriptSidecarFoldChanges, error) {
			return transcriptSidecarFoldChanges{}, c.finish()
		}, nil
	}
}

func (f *TranscriptFiles) acquireTranscriptIndex(ctx context.Context, id string, opts transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	if opts.ReadID == "" {
		opts.ReadID = newUUID()
	}
	var report transcriptIndexReadReport
	for range maxPinAttempts {
		pin, attempt, err := f.openTranscriptSidecar(ctx, id, opts, composeTranscriptSidecar(ctx, id))
		addCommittedReport(&report, attempt)
		report.TotalEntries = attempt.TotalEntries
		if sidecarCause(err) == transcriptIndexSnapshotChanged {
			continue
		}
		if err != nil {
			return nil, report, err
		}
		if err := f.freezeTranscriptOpen(ctx, id, pin, &report); err != nil {
			return nil, report, errors.Join(err, pin.Close())
		}
		return pin, report, nil
	}
	return nil, report, sidecarFailure(transcriptIndexSnapshotChanged, nil)
}

func (f *TranscriptFiles) freezeTranscriptOpen(ctx context.Context, id string, pin transcriptIndexPin, report *transcriptIndexReadReport) error {
	if f.quiet {
		return nil
	}
	if f.loadedIndexedInboxCut(id) == nil {
		r := deliveryIndexRead{ctx: ctx, pin: pin}
		cut, err := readRetainedInboxCut(&r)
		addCommittedReport(report, r.receipt.transcriptIndexReadReport)
		if err != nil {
			return err
		}
		f.installRetainedInboxCut(ctx, id, cut)
	}
	f.queueIndexedDiscordReplay(id, pin.Metadata().Binding)
	return nil
}

// Only recognized derived storage names are skipped by legacy placement
// enumeration. Arbitrary gen- files still refuse an exact work replay pin.
func isTranscriptSidecarFile(name string) bool {
	base, suffix, found := strings.Cut(name, ".jsonl.idx")
	if !found || !strings.HasPrefix(base, "gen-") {
		return false
	}
	encoded := strings.TrimPrefix(base, "gen-")
	id, err := hex.DecodeString(encoded)
	if err != nil || len(id) == 0 || hex.EncodeToString(id) != encoded {
		return false
	}
	if suffix == "" || suffix == ".intent" {
		return true
	}
	suffix = strings.TrimSuffix(strings.TrimSuffix(suffix, ".backing"), ".pages")
	if suffix == "" || suffix[0] != '.' || len(suffix) == 1 {
		return false
	}
	// CreateTemp uses a decimal suffix for the immutable pages file.
	for _, digit := range suffix[1:] {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return strings.HasSuffix(name, ".pages") || strings.HasSuffix(name, ".pages.backing")
}

func (f *TranscriptFiles) openLiveTranscriptSidecar(file *os.File, source transcriptSidecarSource, id string) (*transcriptSidecarPin, bool) {
	live := f.convEntry(id).indexLive
	if live == nil || !source.matches(live) {
		return nil, false
	}
	pin, _ := pinSidecarFiles(file, source, live)
	if pin == nil {
		f.convEntry(id).indexLive = nil
	}
	return pin, pin == nil
}

func transcriptIndexCommittedMembership(ctx context.Context, pin transcriptIndexPin, loc transcriptIndexLocator) (publication int, report transcriptIndexReadReport, err error) {
	if loc.Binding != pin.Metadata().Binding {
		return 0, report, sidecarFailure(transcriptIndexSnapshotChanged, nil)
	}
	var root committedIndexRoot
	if err = readCommittedPage(ctx, pin, "", &root, true, &report); err != nil {
		return
	}
	if err = root.refusal(); err != nil || loc.Kind != "message" {
		return
	}
	err = readCommittedPage(ctx, pin, "member/"+loc.EntryID, &publication, false, &report)
	if err == nil && publication != 0 && (publication <= loc.Ordinal || publication > loc.Binding.LastOrdinal) {
		err = badCommittedPage("membership")
	}
	return
}
