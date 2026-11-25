package conversation

import (
	"container/list"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An archived transcript is stored compressed and never changes while it stays
// archived, yet every historical read (a Jobs run's transcript evidence is
// read once per run, and many runs name the same conversation) decompressed
// and parsed the whole file in a throwaway view and dropped it. The seam
// transcript built from it is kept here for the next read of the same
// archived file, keyed by the file's path, size and modification time, so a
// file that is restored, replaced or archived again is read afresh.
//
// The cache holds at most historicalCacheBytes of archived file size (the
// parsed transcript is several times that), least recently used out first,
// and no single transcript above historicalCacheMaxEntry.
const (
	historicalCacheBytes    = 32 << 20
	historicalCacheMaxEntry = 8 << 20
)

type historicalKey struct {
	path    string
	size    int64
	modTime int64
}

type historicalEntry struct {
	id         seam.OpaqueID
	key        historicalKey
	transcript seam.Transcript
	element    *list.Element
}

var historicalCache = struct {
	mu      sync.Mutex
	entries map[seam.OpaqueID]*historicalEntry
	order   *list.List // front is most recently used
	bytes   int64
}{entries: map[seam.OpaqueID]*historicalEntry{}, order: list.New()}

// archivedKeyOf names the archived file as it is now, and says whether the
// conversation is archived at all: a conversation with an active transcript
// is read live, never from here.
func archivedKeyOf(files *TranscriptFiles, id seam.OpaqueID) (historicalKey, bool) {
	livePath, _, err := files.path(string(id))
	if err != nil {
		return historicalKey{}, false
	}
	if _, err := statTranscript(livePath); err == nil || !os.IsNotExist(err) {
		return historicalKey{}, false
	}
	archived, err := files.archivePath(string(id))
	if err != nil {
		return historicalKey{}, false
	}
	info, err := statTranscript(archived)
	if err != nil {
		return historicalKey{}, false
	}
	return historicalKey{path: archived, size: info.Size(), modTime: info.ModTime().UnixNano()}, true
}

// cachedHistorical returns the transcript read from the archived file key
// names, if it was read before. The caller must not change it.
func cachedHistorical(id seam.OpaqueID, key historicalKey) (seam.Transcript, bool) {
	started := time.Now()
	historicalCache.mu.Lock()
	entry := historicalCache.entries[id]
	hit := entry != nil && entry.key == key
	if hit {
		historicalCache.order.MoveToFront(entry.element)
	}
	historicalCache.mu.Unlock()
	if !hit {
		return seam.Transcript{}, false
	}
	noteTranscriptRead("historical_transcript", readAvoided, "archived_cache", key.size, time.Since(started))
	return entry.transcript, true
}

// keepHistorical saves a transcript read from the archived file as key
// described it before the read began, so a file replaced during the read is
// not remembered as the new one.
func keepHistorical(id seam.OpaqueID, key historicalKey, transcript seam.Transcript) {
	if key.size > historicalCacheMaxEntry {
		return
	}
	historicalCache.mu.Lock()
	defer historicalCache.mu.Unlock()
	if old := historicalCache.entries[id]; old != nil {
		historicalCache.order.Remove(old.element)
		historicalCache.bytes -= old.key.size
		delete(historicalCache.entries, id)
	}
	entry := &historicalEntry{id: id, key: key, transcript: transcript}
	entry.element = historicalCache.order.PushFront(entry)
	historicalCache.entries[id] = entry
	historicalCache.bytes += key.size
	evicted := 0
	for historicalCache.bytes > historicalCacheBytes {
		last := historicalCache.order.Back()
		if last == nil || last == entry.element {
			break
		}
		old := last.Value.(*historicalEntry)
		historicalCache.order.Remove(last)
		historicalCache.bytes -= old.key.size
		delete(historicalCache.entries, old.id)
		evicted++
	}
	if evicted > 0 {
		slog.Default().Debug("conversation historical transcript cache evicted", "module", string(seam.ModuleConversation),
			"evicted", evicted, "kept", len(historicalCache.entries), "kept_file_bytes", historicalCache.bytes)
	}
}
