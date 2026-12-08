package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// summaryBook is this process's copy of one transcript folder's summaries and
// what it did with them. Every TranscriptFiles over the folder (the active
// view and the archive views made on demand) shares the folder's book.
type summaryBook struct {
	mu       sync.Mutex
	entries  map[string]*transcriptSummary
	gen      map[string]uint64 // changes when this process changes the transcript
	dirty    map[string]bool   // entries newer than their saved file
	building map[string]chan struct{}
	stats    summaryStats
	writeMu  sync.Mutex // orders saves, so the last save is the newest entry
}

var summaryBooks sync.Map // folder -> *summaryBook

func summaryBookKey(root string) string {
	key := filepath.Clean(root)
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	return key
}

func summaryBookFor(root string) *summaryBook {
	value, _ := summaryBooks.LoadOrStore(summaryBookKey(root), &summaryBook{entries: map[string]*transcriptSummary{}, gen: map[string]uint64{},
		dirty: map[string]bool{}, building: map[string]chan struct{}{}, stats: newSummaryStats()})
	return value.(*summaryBook)
}

func (f *TranscriptFiles) book() *summaryBook { return summaryBookFor(f.root) }

// summaryOf adapts the sidecar folds to the existing startup consumers.
func (f *TranscriptFiles) summaryOf(ctx context.Context, id string, _ os.FileInfo) (*transcriptSummary, error) {
	var sum *transcriptSummary
	err := withIndexedFactRead(ctx, f, id, "boot_summary", "", 0, transcriptIndexTolerant, func(r *indexedFactRead) error {
		var catalog transcriptIndexCatalog
		if err := r.readCatalog(ctx, &catalog); err != nil {
			return err
		}
		fold, _, err := r.summaryFold(ctx)
		if err != nil {
			return err
		}
		sum = fold.summary(id, catalog, r.TotalEntries)
		// Preserve the old rollover consumer's result shape until it moves
		// to the named posting directly.
		if len(fold.Rollovers) > 0 {
			sum.Rollovers, _, err = r.factValues(ctx, factRollover, 0, false)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if sum == nil {
		return nil, os.ErrNotExist
	}
	return sum, nil
}

// saveSummary writes the newest summary this process holds for id when it is
// newer than the saved one. A failed save is logged; the summary is made
// again from the transcript when next needed.
func (f *TranscriptFiles) saveSummary(id string) {
	b := f.book()
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	b.mu.Lock()
	sum := b.entries[id]
	dirty := b.dirty[id] && sum != nil
	delete(b.dirty, id)
	b.mu.Unlock()
	if !dirty {
		return
	}
	path, err := f.summaryPath(id)
	if err == nil {
		err = writeSummaryFile(path, sum)
	}
	if err != nil {
		slog.Default().Info("conversation transcript summary not saved", "module", string(seam.ModuleConversation), "conversation_id", id,
			"cause", err.Error(), "effect", "the summary is made again from the transcript the next time it is needed")
	}
}

// noteAppendedLocked brings the conversation's summary up to the lines just
// appended to state. The caller holds f.mu, so no other append to it runs;
// saveSummary writes it once the lock is released.
func (f *TranscriptFiles) noteAppendedLocked(id, path string, state *transcriptFileState) {
	b := f.book()
	info, err := os.Stat(path)
	var sum *transcriptSummary
	if err == nil {
		sum = summarizeState(id, state)
		sum.Size, sum.ModTime = info.Size(), info.ModTime().UnixNano()
		f.noteCachedSize(id, state, info.Size()) // the parse cache's budget counts the grown file
	}
	b.mu.Lock()
	b.gen[id]++
	if sum != nil {
		b.entries[id], b.dirty[id] = sum, true
	} else {
		delete(b.entries, id)
	}
	b.mu.Unlock()
	if err != nil {
		slog.Default().Debug("conversation transcript summary not updated after an append", "module", string(seam.ModuleConversation),
			"conversation_id", id, "cause", err.Error(), "effect", "the summary is made again from the transcript the next time it is needed")
	}
}

// moveSummary follows a transcript moved from one folder to another: the
// summary file goes along (a rename keeps the transcript's size and time),
// and neither book keeps an entry for it. A summary that does not move is
// made again where the transcript now is.
func (f *TranscriptFiles) moveSummary(id, fromRoot, toRoot string) {
	own, err := f.summaryPath(id)
	if err != nil {
		return
	}
	from := filepath.Join(summaryHome(fromRoot, id), summaryFolder, filepath.Base(own))
	for _, b := range []*summaryBook{summaryBookFor(fromRoot), summaryBookFor(toRoot)} {
		b.mu.Lock()
		b.gen[id]++
		delete(b.entries, id)
		delete(b.dirty, id)
		b.mu.Unlock()
	}
	to := filepath.Join(summaryHome(toRoot, id), summaryFolder, filepath.Base(from))
	err = os.MkdirAll(filepath.Dir(to), 0o700)
	if err == nil {
		err = os.Rename(from, to)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Default().Debug("conversation transcript summary not moved with its transcript", "module", string(seam.ModuleConversation),
			"conversation_id", id, "cause", err.Error(), "effect", "it is made again from the transcript where it now is")
	}
}

// summaryHome is the folder whose summaries/ holds id's summary for the transcripts folder root: root itself, or, for
// the archive, the month folder its archived transcript is in (transcript_archive_months.go).
func summaryHome(root, id string) string {
	if isArchiveRoot(root) {
		return archiveDirOf(root, id)
	}
	return root
}

// dropTranscriptSummary forgets the summary of a transcript of folder root
// that was deleted.
func dropTranscriptSummary(root, id string) {
	f := &TranscriptFiles{root: root}
	b := f.book()
	b.mu.Lock()
	b.gen[id]++
	delete(b.entries, id)
	delete(b.dirty, id)
	b.mu.Unlock()
	if path, err := f.summaryPath(id); err == nil {
		if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Default().Debug("conversation transcript summary of a deleted transcript not removed", "module", string(seam.ModuleConversation),
				"conversation_id", id, "cause", fmt.Sprint(err))
		}
	}
}

func (r *indexedFactRead) summaryFold(ctx context.Context) (*transcriptIndexSummaryFold, transcriptIndexSummaryRoot, error) {
	var root transcriptIndexSummaryRoot
	if err := r.section(ctx, transcriptIndexSummarySection, "", &root); err != nil {
		return nil, root, err
	}
	if root.Checkpoint < 0 || root.Through < root.Checkpoint || root.Through > r.TotalEntries {
		return nil, root, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("invalid boot summary delta range")}
	}
	fold := newTranscriptIndexSummaryFold()
	if err := r.section(ctx, transcriptIndexSummarySection, "fold", fold); err != nil {
		return nil, root, err
	}
	for i := root.Checkpoint; i < root.Through; i++ {
		var delta transcriptIndexSummaryDelta
		if err := r.section(ctx, transcriptIndexSummarySection, indexedSummaryDeltaKey(i+1), &delta); err != nil {
			return nil, root, err
		}
		if delta.Ordinal <= fold.Ordinal || delta.Ordinal > r.TotalEntries {
			return nil, root, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("invalid boot summary delta ordinal")}
		}
		fold.apply(delta)
	}
	return fold, root, nil
}
