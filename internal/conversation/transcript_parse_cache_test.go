package conversation

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// What these show (gormlin_bugs:275): the first-boot run evidence export read
// every run's transcripts through the parse cache, which kept all of them
// (1.26 GB live on Jeff's machine). An export of many conversations must leave
// none of them parsed in memory, and ordinary reads must leave the cache
// within its byte budget while a conversation in use stays parsed.

func cacheHeld(files *TranscriptFiles) (int, int64) {
	files.mapMu.Lock()
	defer files.mapMu.Unlock()
	return len(files.open), files.cache.bytes
}

func liveHeapBytes() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestHistoricalExportOfManyConversationsKeepsNoneParsed(t *testing.T) {
	const conversations, turns = 40, 20
	dir := t.TempDir()
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	var fileBytes int64
	for i := 0; i < conversations; i++ {
		fileBytes += writeProfileTranscript(t, dir, i, turns, start)
	}
	files, err := NewTranscriptFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{transcriptFiles: files}
	before := liveHeapBytes()
	for i := 0; i < conversations; i++ {
		transcript, err := store.LoadHistoricalTranscript(context.Background(), seam.OpaqueID(profileConversationID(i)))
		if err != nil {
			t.Fatal(err)
		}
		if len(transcript.Entries) == 0 {
			t.Fatalf("conversation %d exported no entries", i)
		}
	}
	grew := int64(liveHeapBytes()) - int64(before)
	held, bytes := cacheHeld(files)
	t.Logf("exported %d conversations, %.1f MB of transcript; parse cache holds %d (%d bytes); live heap grew %.1f MB",
		conversations, float64(fileBytes)/(1<<20), held, bytes, float64(grew)/(1<<20))
	if held != 0 || bytes != 0 {
		t.Fatalf("parse cache holds %d conversations (%d bytes) after an export, want none", held, bytes)
	}
	if grew > fileBytes/4 {
		t.Fatalf("live heap grew %d bytes over an export of %d transcript bytes; the parsed transcripts were kept", grew, fileBytes)
	}
	// A conversation the cache already holds is read through it, not parsed again.
	if _, _, err := files.committedSnapshot(context.Background(), profileConversationID(0)); err != nil {
		t.Fatal(err)
	}
	loads := files.loads.Load()
	if _, err := store.LoadHistoricalTranscript(context.Background(), seam.OpaqueID(profileConversationID(0))); err != nil {
		t.Fatal(err)
	}
	if files.loads.Load() != loads {
		t.Fatal("an export of a cached conversation parsed it again")
	}
}

func TestParseCacheStaysWithinBudgetAndKeepsConversationsInUse(t *testing.T) {
	const conversations, turns = 30, 20
	budget := transcriptCacheBudget
	transcriptCacheBudget = 4 << 20
	defer func() { transcriptCacheBudget = budget }()
	dir := t.TempDir()
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	var fileBytes int64
	for i := 0; i < conversations; i++ {
		fileBytes += writeProfileTranscript(t, dir, i, turns, start)
	}
	files, err := NewTranscriptFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	inUse := profileConversationID(0)
	live.mu.Lock()
	live.attachments["cache-test-attachment"] = &seam.ConversationAttachment{AttachmentID: "cache-test-attachment", ConversationID: seam.OpaqueID(inUse)}
	live.mu.Unlock()
	defer func() {
		live.mu.Lock()
		delete(live.attachments, "cache-test-attachment")
		live.mu.Unlock()
	}()
	waitIdle := func() {
		deadline := time.Now().Add(10 * time.Second)
		for files.cache.evicting.Load() {
			if time.Now().After(deadline) {
				t.Fatal("eviction pass did not finish")
			}
			time.Sleep(time.Millisecond)
		}
	}
	counts := map[string]int{}
	for i := 0; i < conversations; i++ {
		id := profileConversationID(i)
		_, messages, err := files.committedSnapshot(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		counts[id] = len(messages)
		waitIdle()
	}
	held, bytes := cacheHeld(files)
	heap := liveHeapBytes()
	t.Logf("read %d conversations, %.1f MB of transcript; cache holds %d (%.1f MB) of budget %.1f MB; %d evicted; live heap %.1f MB",
		conversations, float64(fileBytes)/(1<<20), held, float64(bytes)/(1<<20), float64(transcriptCacheBudget)/(1<<20),
		files.cache.evictions.Load(), float64(heap)/(1<<20))
	if bytes > transcriptCacheBudget {
		t.Fatalf("parse cache holds %d bytes, over its %d byte budget", bytes, transcriptCacheBudget)
	}
	if files.openState(inUse) == nil {
		t.Fatal("the conversation open in a chat was evicted")
	}
	if files.cache.evictions.Load() == 0 {
		t.Fatal("nothing was evicted")
	}
	// A dropped conversation reads back the same, parsed again from disk.
	dropped := profileConversationID(1)
	if files.openState(dropped) != nil {
		t.Fatalf("conversation %s was not the least recently used one evicted", dropped)
	}
	loads := files.loads.Load()
	_, messages, err := files.committedSnapshot(context.Background(), dropped)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != counts[dropped] || files.loads.Load() != loads+1 {
		t.Fatalf("re-read of an evicted conversation: %d messages (want %d), %d parses (want 1)", len(messages), counts[dropped], files.loads.Load()-loads)
	}
	if _, kept := files.cache.evicted[dropped]; kept {
		t.Fatal("the re-read did not take the evicted conversation's memo")
	}
	waitIdle()
}
