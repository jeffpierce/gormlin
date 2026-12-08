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

// summaries returns each qualified boot summary in folder order. A transcript
// removed while qualifying its cut is omitted.
func (f *TranscriptFiles) summaries(ctx context.Context) ([]summaryEntry, error) {
	started := time.Now()
	listed, err := f.listTranscripts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]summaryEntry, len(listed))
	if err := f.fillSummaries(ctx, listed, out); err != nil {
		return nil, err
	}
	b := f.book()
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

func (f *TranscriptFiles) fillSummaries(ctx context.Context, listed []listedTranscript, out []summaryEntry) error {
	workers := min(runtime.GOMAXPROCS(0), len(listed))
	next := make(chan int)
	var wg sync.WaitGroup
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
			}
		}()
	}
send:
	for i := range listed {
		select {
		case <-ctx.Done():
			break send
		case next <- i:
		}
	}
	close(next)
	wg.Wait()
	return ctx.Err()
}

// catalogSummaries is the catalog-only batch for the list route. It keeps
// summaryEntry's error behavior while opening no boot fold or fact bodies.
func (f *TranscriptFiles) catalogSummaries(ctx context.Context) ([]summaryEntry, error) {
	listed, err := f.listTranscripts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]summaryEntry, 0, len(listed))
	for _, row := range listed {
		facts, err := f.conversationFacts(ctx, seam.OpaqueID(row.id), nil)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		sum := &transcriptSummary{Version: transcriptSummaryVersion}
		if err != nil {
			sum.FactsErr = factsErrorOf(err)
		} else {
			sum.Facts = &facts
		}
		out = append(out, summaryEntry{row.id, sum})
	}
	return out, nil
}
