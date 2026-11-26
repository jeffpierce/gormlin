package conversation

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// listedTranscript is one transcript file of the folder and what the folder
// listing says of its size and time.
type listedTranscript struct {
	id   string
	info os.FileInfo
}

// summaryEntry is one transcript's conversation id and summary.
type summaryEntry struct {
	id  string
	sum *transcriptSummary
}

// listTranscripts lists the conversations that have a transcript file in this
// folder (for the archive: in it and in each of its month folders, transcript_archive_months.go). A file whose
// name is not a transcript name is not a conversation.
func (f *TranscriptFiles) listTranscripts(ctx context.Context) ([]listedTranscript, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dirs := []string{f.root}
	if isArchiveRoot(f.root) {
		dirs = archiveDirs(f.root)
	}
	var out []listedTranscript
	seen := map[string]bool{}
	for i, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if i > 0 && errors.Is(err, os.ErrNotExist) {
			continue // a month folder deleted by hand since the archive was listed
		}
		if err != nil {
			return nil, fmt.Errorf("list conversation transcripts in %s: %w", dir, err)
		}
		for _, t := range listTranscriptEntries(dir, entries) {
			if !seen[t.id] {
				seen[t.id] = true
				out = append(out, t)
			}
		}
	}
	return out, nil
}

// listTranscriptEntries is the transcripts among one folder's entries. An archive folder's are noted in the archive's
// index of which month holds which transcript (flat ones as flat), so a listing corrects what the index remembered.
func listTranscriptEntries(dir string, entries []os.DirEntry) []listedTranscript {
	month, archiveRoot := "", ""
	switch {
	case isArchiveMonthDir(dir):
		month, archiveRoot = filepath.Base(dir), filepath.Dir(dir)
	case isArchiveRoot(dir):
		archiveRoot = dir
	}
	out := make([]listedTranscript, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "gen-") {
			continue
		}
		if compressed := strings.TrimSuffix(name, gzSuffix); compressed != name {
			// An archived transcript is stored compressed (transcript_gzip.go); a leftover duplicate of an
			// active or plain one is not a second conversation.
			if !strings.HasSuffix(compressed, ".jsonl") || shadowedArchiveCopy(dir, compressed) {
				continue
			}
			name = compressed
		} else if !strings.HasSuffix(name, ".jsonl") || shadowedMonthlyArchive(dir, name) {
			continue
		}
		raw, decodeErr := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(name, "gen-"), ".jsonl"))
		if decodeErr != nil || len(raw) == 0 {
			slog.Default().Warn("conversation transcript name is not a conversation identity", "effect", "the file is ignored and its conversation is not listed", "module", string(seam.ModuleConversation),
				"file", name, "error", decodeErr)
			continue
		}
		info, _ := entry.Info() // a missing listing is read again by summaryOf
		if archiveRoot != "" {
			observeArchived(archiveRoot, name, month)
		}
		out = append(out, listedTranscript{id: string(raw), info: info})
	}
	return out
}

// summaries returns the summary of every transcript in the folder, in the
// folder's order. Summaries this process holds are used as they are; the
// rest are read from their saved files or made from their transcripts, many
// at once. A transcript removed meanwhile is left out.
func (f *TranscriptFiles) summaries(ctx context.Context) ([]summaryEntry, error) {
	started := time.Now()
	listed, err := f.listTranscripts(ctx)
	if err != nil {
		return nil, err
	}
	b := f.book()
	out := make([]summaryEntry, len(listed))
	var misses []int
	b.mu.Lock()
	for i, t := range listed {
		if held := b.entries[t.id]; held.describes(t.info) {
			out[i] = summaryEntry{t.id, held}
		} else {
			misses = append(misses, i)
		}
	}
	b.mu.Unlock()
	if len(misses) > 0 {
		if err = f.fillSummaries(ctx, listed, misses, out); err != nil {
			return nil, err
		}
	}
	b.mu.Lock()
	b.stats.known = len(listed)
	b.stats.took += time.Since(started)
	b.mu.Unlock()
	kept := out[:0]
	for _, e := range out {
		if e.sum != nil {
			kept = append(kept, e)
		}
	}
	return kept, nil
}

// fillSummaries gets the missing summaries with one worker per processor,
// logging progress when summaries are being made from transcripts.
func (f *TranscriptFiles) fillSummaries(ctx context.Context, listed []listedTranscript, misses []int, out []summaryEntry) error {
	b := f.book()
	started, rebuiltBefore := time.Now(), b.rebuiltTotal()
	workers := runtime.GOMAXPROCS(0)
	if workers > len(misses) {
		workers = len(misses)
	}
	next := make(chan int)
	var wg sync.WaitGroup
	var done atomic.Int64
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				t := listed[i]
				sum, err := f.summaryOf(ctx, t.id, t.info)
				switch {
				case err == nil:
					out[i] = summaryEntry{t.id, sum}
				case errors.Is(err, os.ErrNotExist), ctx.Err() != nil:
				default:
					out[i] = summaryEntry{t.id, &transcriptSummary{Version: transcriptSummaryVersion, Unreadable: err.Error()}}
				}
				f.noteSummaryProgress(int(done.Add(1)), len(misses), rebuiltBefore, started)
			}
		}()
	}
	for _, i := range misses {
		if ctx.Err() != nil {
			break
		}
		next <- i
	}
	close(next)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	if rebuilt := b.rebuiltTotal() - rebuiltBefore; rebuilt > 0 {
		var r summaryReport
		r.add(b)
		slog.Default().Info("conversation transcript summaries rebuilt", "module", string(seam.ModuleConversation), "receipt", true,
			"transcripts", len(listed), "rebuilt", rebuilt, "rebuilt_by", countText(r.rebuiltBy), "workers", workers,
			"elapsed_ms", time.Since(started).Milliseconds())
	}
	return nil
}

// noteSummaryProgress logs each tenth of a batch in which summaries are
// being made from transcripts (a first start, or many changed files).
func (f *TranscriptFiles) noteSummaryProgress(done, of, rebuiltBefore int, started time.Time) {
	step := of / 10
	if step == 0 || done%step != 0 || done == of {
		return
	}
	rebuilt := f.book().rebuiltTotal() - rebuiltBefore
	if rebuilt == 0 {
		return
	}
	slog.Default().Info("conversation transcript summaries: building", "module", string(seam.ModuleConversation),
		"done", done, "of", of, "rebuilt", rebuilt, "elapsed_ms", time.Since(started).Milliseconds())
}
