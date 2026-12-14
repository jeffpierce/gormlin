package conversation

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// summaryBook is this process's summaries of one transcript folder, and the coordinate it last
// read for each transcript. A summary is made from the head and tail of a transcript file
// (readTranscriptLite) the way Claude Code lists sessions, or from the read window a conversation
// already has in memory, and kept while the file keeps the size and time it was made from. A
// held coordinate is the head and owner a read of the transcript's two ends answered with
// (coordinate_read.go), kept the same way: a repeated coordinate read is one stat of the file.
// Nothing is written to disk.
type summaryBook struct {
	mu      sync.Mutex
	entries map[string]*transcriptSummary
	coords  map[string]heldCoordinate
	stats   summaryStats
}

// heldCoordinate is the coordinate this process read for a transcript, with the size and time of
// the file it was read from.
type heldCoordinate struct {
	head    Head
	owner   string
	size    int64
	modTime int64
}

func (c heldCoordinate) describes(info os.FileInfo) bool {
	return info != nil && c.size == info.Size() && c.modTime == info.ModTime().UnixNano()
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
	value, _ := summaryBooks.LoadOrStore(summaryBookKey(root), &summaryBook{entries: map[string]*transcriptSummary{},
		coords: map[string]heldCoordinate{}, stats: newSummaryStats()})
	return value.(*summaryBook)
}

func (f *TranscriptFiles) book() *summaryBook { return summaryBookFor(f.root) }

// summaryOf is the summary of the transcript as info describes it: the one
// held in memory, else one made from the head and tail of the file.
func (f *TranscriptFiles) summaryOf(ctx context.Context, id string, info os.FileInfo) (*transcriptSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b := f.book()
	b.mu.Lock()
	held := b.entries[id]
	b.mu.Unlock()
	if held.describes(info) {
		b.mu.Lock()
		b.stats.reused++
		b.mu.Unlock()
		return held, nil
	}
	path, _, err := f.path(id)
	if err != nil {
		return nil, err
	}
	sum, err := f.buildSummary(id, path)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.entries[id] = sum
	b.stats.rebuilt["summary_missing"]++
	b.stats.parsed["summary_missing"]++
	b.mu.Unlock()
	return sum, nil
}

// buildSummary summarizes the head and tail of the transcript file.
func (f *TranscriptFiles) buildSummary(id, path string) (*transcriptSummary, error) {
	_, transcriptID, err := f.path(id)
	if err != nil {
		return nil, err
	}
	// Open windows include facts that lie outside a short listing tail.
	if f.openState(id) != nil {
		unlock := f.lockConv(id, "summarize_window")
		if state := f.openState(id); state != nil {
			defer unlock()
			info, err := statTranscript(path)
			if err != nil {
				return nil, err
			}
			sum := summarizeState(id, state)
			sum.Size, sum.ModTime = info.Size(), info.ModTime().UnixNano()
			return sum, nil
		}
		unlock()
	}
	info, err := statTranscript(path)
	if err != nil {
		return nil, err
	}
	state, err := readTranscriptLite(path, id, transcriptID)
	if err != nil {
		return nil, err
	}
	// Boot already reads the tail of every active file. Separate any
	// interrupted record now, before a cold append can join it.
	if state.tailUncertain && !f.quiet {
		unlock := f.lockConv(id, "recover_torn_line")
		defer unlock()
		err := finishTornTranscriptLine(id, path)
		if err != nil {
			return nil, err
		}
		state, err = readTranscriptLite(path, id, transcriptID)
		if err != nil {
			return nil, err
		}
		info, err = statTranscript(path)
		if err != nil {
			return nil, err
		}
	}
	sum := summarizeState(id, state)
	sum.Size, sum.ModTime = info.Size(), info.ModTime().UnixNano()
	return sum, nil
}

// Keep the summary of a freshly read window for use after eviction.
func (f *TranscriptFiles) noteAppendedLocked(id, path string, state *transcriptFileState) {
	b := f.book()
	info, err := statTranscript(path)
	sum := summarizeState(id, state)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil {
		delete(b.entries, id)
		delete(b.coords, id)
		return
	}
	sum.Size, sum.ModTime = info.Size(), info.ModTime().UnixNano()
	b.entries[id] = sum
	// The state is the file's own lines, so the head it folds is the file's head.
	if sum.Head != nil && sum.Owner != nil {
		b.coords[id] = heldCoordinate{head: *sum.Head, owner: *sum.Owner, size: sum.Size, modTime: sum.ModTime}
	}
}

// savedSummary is the summary held in memory for id when it describes the
// transcript as info does, else nil. It never reads the transcript.
func (f *TranscriptFiles) savedSummary(id string, info os.FileInfo) *transcriptSummary {
	b := f.book()
	b.mu.Lock()
	defer b.mu.Unlock()
	if held := b.entries[id]; held.describes(info) {
		return held
	}
	return nil
}

// heldCoordinateOf is the conversation's coordinate this process read, when the transcript still has
// the size and time it had then. It never reads the transcript: one stat answers a repeated
// coordinate read, so a closed chat or a month of archived transcripts polled for their coordinate
// costs a stat each, not a parse each. The caller holds the conversation's lock.
func (f *TranscriptFiles) heldCoordinateOf(id string) (Head, string, bool) {
	path, _, err := f.path(id)
	if err != nil {
		return Head{}, "", false
	}
	info, err := statTranscript(path)
	if err != nil {
		return Head{}, "", false
	}
	b := f.book()
	b.mu.Lock()
	defer b.mu.Unlock()
	held, ok := b.coords[id]
	if !ok || !held.describes(info) {
		return Head{}, "", false
	}
	return held.head, held.owner, true
}

// rememberCoordinate keeps the coordinate this process read for the transcript as it is now. The
// caller holds the conversation's lock, so an append cannot land between the read and this stat.
func (f *TranscriptFiles) rememberCoordinate(id string, head Head, owner string) {
	path, _, err := f.path(id)
	if err != nil {
		return
	}
	info, err := statTranscript(path)
	if err != nil {
		return
	}
	b := f.book()
	b.mu.Lock()
	b.coords[id] = heldCoordinate{head: head, owner: owner, size: info.Size(), modTime: info.ModTime().UnixNano()}
	b.mu.Unlock()
}

// forgetSummary drops what the book of folder root holds for id (the
// transcript was moved or deleted).
func forgetSummary(root, id string) {
	b := summaryBookFor(root)
	b.mu.Lock()
	delete(b.entries, id)
	delete(b.coords, id)
	b.mu.Unlock()
}
