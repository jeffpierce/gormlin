package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const ordinaryDispatchHistory = "ordinary_dispatch_history"

type dispatchIndexContextKey struct{}

type dispatchIndexRead struct {
	reason string
	readID string
}

func withDispatchIndexRead(ctx context.Context, read dispatchIndexRead) context.Context {
	return context.WithValue(ctx, dispatchIndexContextKey{}, read)
}

var backgroundTranscriptRebuilds = make(chan struct{}, 1)

const transcriptIndexRebuildTimeout = 2 * time.Minute

func (f *TranscriptFiles) acquireTranscriptIndex(ctx context.Context, id string, opts transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, transcriptIndexReadReport{}, err
	}
	read, _ := ctx.Value(dispatchIndexContextKey{}).(dispatchIndexRead)
	if read.reason != ordinaryDispatchHistory || read.readID == "" {
		return nil, transcriptIndexReadReport{}, &transcriptIndexError{Cause: transcriptIndexUnavailable}
	}
	// Dispatch catch-up happens on the normal send path and is sampled at
	// DEBUG; rebuilds, refusals and fallbacks have their own durable receipts.
	opts.Reason, opts.ReadID, opts.DeferRebuild, opts.Unsampled = read.reason, read.readID, true, false
	return f.tryAcquireDispatchIndex(ctx, id, opts)
}

func committedDispatchFolds(id string, ctx context.Context) transcriptSidecarFoldFactory {
	return func(base transcriptIndexPin) (transcriptIndexApplier, func() (transcriptSidecarFoldChanges, error), error) {
		var fold *committedIndexFold
		if base == nil {
			fold = newCommittedIndexFold(id)
		} else {
			var err error
			fold, _, err = restoreCommittedIndexFold(ctx, base)
			if err != nil {
				return nil, nil, err
			}
		}
		finish := func() (transcriptSidecarFoldChanges, error) {
			changes := transcriptSidecarFoldChanges{}
			for key, data := range fold.takePages() {
				changes.Pages = append(changes.Pages, transcriptSidecarSectionPage{Section: transcriptIndexCommittedSection, Key: key, Data: data})
			}
			return changes, nil
		}
		return fold, finish, nil
	}
}

func (f *TranscriptFiles) tryAcquireDispatchIndex(ctx context.Context, id string, opts transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	factory := committedDispatchFolds(id, ctx)
	opts.DeferRebuild = true
	pin, report, err := f.openTranscriptSidecar(ctx, id, opts, factory)
	if err != nil {
		return nil, report, f.dispatchIndexFailure(ctx, id, opts, err)
	}
	raw, pageReport, err := pin.ReadSectionPage(ctx, transcriptIndexCommittedSection, "")
	addCommittedReport(&report, pageReport)
	if err != nil {
		_ = pin.Close()
		return nil, report, f.dispatchIndexFailure(ctx, id, opts, err)
	}
	if len(raw) == 0 {
		if closeErr := pin.Close(); closeErr != nil {
			return nil, report, f.dispatchIndexFailure(ctx, id, opts, closeErr)
		}
		stale := sidecarFailure(transcriptIndexVersionMismatch, errors.New("committed fold page missing"))
		opts.ForceRebuild = true
		return nil, report, f.dispatchIndexFailure(ctx, id, opts, stale)
	}
	var root committedIndexRoot
	if err = json.Unmarshal(raw, &root); err != nil || root.Head.HeadID == "" {
		if err == nil {
			err = errors.New("committed fold root is empty")
		}
		return nil, report, f.dispatchIndexFailure(ctx, id, opts, sidecarFailure(transcriptIndexChecksumMismatch, err))
	}
	return pin, report, nil
}

func (f *TranscriptFiles) dispatchIndexFailure(ctx context.Context, id string, opts transcriptIndexReadOptions, causeErr error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cause := sidecarCause(causeErr)
	if cause == transcriptIndexMissing || cause == transcriptIndexPrefixChanged || cause == transcriptIndexVersionMismatch || cause == transcriptIndexBackingMissing {
		f.startDispatchIndexRebuild(id, opts)
	}
	slog.Default().Warn("conversation dispatch history index fallback", "module", "conversation",
		"conversation_id", id, "cause", string(cause), "read_id", opts.ReadID)
	return sidecarFailure(transcriptIndexUnavailable, causeErr)
}

func (f *TranscriptFiles) startDispatchIndexRebuild(id string, opts transcriptIndexReadOptions) {
	select {
	case backgroundTranscriptRebuilds <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-backgroundTranscriptRebuilds }()
		ctx, cancel := context.WithTimeout(context.Background(), transcriptIndexRebuildTimeout)
		defer cancel()
		opts.DeferRebuild = false
		pin, _, err := f.openTranscriptSidecar(ctx, id, opts, committedDispatchFolds(id, ctx))
		if pin != nil {
			if closeErr := pin.Close(); closeErr != nil {
				slog.Default().Warn("conversation transcript sidecar rebuild close failed", "module", "conversation",
					"conversation_id", id, "cause", closeErr.Error(), "read_id", opts.ReadID)
			}
		}
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			slog.Default().Warn("conversation transcript sidecar rebuild failed", "module", "conversation",
				"conversation_id", id, "cause", sidecarCause(err), "read_id", opts.ReadID)
		}
	}()
}

func newDispatchIndexReadID() string { return string(seam.NewOpaqueID()) }
