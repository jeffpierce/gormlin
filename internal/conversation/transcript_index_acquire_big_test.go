package conversation

import (
	"context"
	"os"
	"reflect"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestDispatchIndexOnALargeTranscript is a measurement, not a regression
// gate: it writes a synthetic transcript of GORMLIN_DISPATCH_BIG_TURNS turns
// (about 46 KB each) and times today's reader against the indexed dispatch
// read on the same file. Skipped unless the variable is set.
func TestDispatchIndexOnALargeTranscript(t *testing.T) {
	turns, _ := strconv.Atoi(os.Getenv("GORMLIN_DISPATCH_BIG_TURNS"))
	if turns <= 0 {
		t.Skip("set GORMLIN_DISPATCH_BIG_TURNS to run")
	}
	floor := turns - 4
	dir := t.TempDir()
	size := writeProfileTranscript(t, dir, 3, turns, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	id := seam.OpaqueID(profileConversationID(3))
	t.Logf("synthetic transcript: %d turns, %d bytes, floor %d", turns, size, floor)

	measure := func(label string, read func() (seam.Transcript, error)) seam.Transcript {
		t.Helper()
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		start := time.Now()
		out, err := read()
		elapsed := time.Since(start)
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		t.Logf("%-34s %8d ms  alloc %7d MB  entries %d", label, elapsed.Milliseconds(),
			(after.TotalAlloc-before.TotalAlloc)>>20, len(out.Entries))
		return out
	}

	cold, err := NewTranscriptFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	legacyStore := &Store{transcriptFiles: cold}
	legacy := measure("legacy reader, cold", func() (seam.Transcript, error) {
		return legacyStore.loadOrdinaryDispatchLegacy(context.Background(), id, floor)
	})
	measure("legacy reader, warm", func() (seam.Transcript, error) {
		return legacyStore.loadOrdinaryDispatchLegacy(context.Background(), id, floor)
	})

	files, err := NewTranscriptFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{transcriptFiles: files}
	path, _, err := files.path(string(id))
	if err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)
	first := measure("dispatch, no sidecar (fallback)", func() (seam.Transcript, error) {
		return store.LoadOrdinaryDispatchTranscript(context.Background(), id, floor)
	})
	rebuildStart := time.Now()
	deadline := rebuildStart.Add(transcriptIndexRebuildTimeout + 30*time.Second)
	for {
		_, statErr := os.Stat(transcriptSidecarPath(path))
		if statErr == nil && len(backgroundTranscriptRebuilds) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background rebuild did not finish; rebuild receipts %v", logs.records(transcriptSidecarRebuildMessage))
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, record := range logs.records(transcriptSidecarRebuildMessage) {
		t.Logf("rebuild receipt: outcome %v elapsed_ms %v transcript_bytes_read %v lines_decoded %v cause %v",
			record["outcome"], record["elapsed_ms"], record["transcript_bytes_read"], record["lines_decoded"], record["cause"])
	}
	t.Logf("background rebuild observed done after %d ms", time.Since(rebuildStart).Milliseconds())
	hit := measure("dispatch, sidecar hit", func() (seam.Transcript, error) {
		return store.LoadOrdinaryDispatchTranscript(context.Background(), id, floor)
	})
	if err := files.AppendFact(context.Background(), string(id), "dispatch-big", true); err != nil {
		t.Fatal(err)
	}
	catchUp := measure("dispatch, catch-up after an append", func() (seam.Transcript, error) {
		return store.LoadOrdinaryDispatchTranscript(context.Background(), id, floor)
	})
	for label, got := range map[string]seam.Transcript{"fallback": first, "hit": hit, "catch_up": catchUp} {
		if !reflect.DeepEqual(got.Entries, legacy.Entries) || got.HistoryFloor != legacy.HistoryFloor {
			t.Fatalf("%s entries differ from the legacy reader: %v vs %v", label, dispatchGenerations(got.Entries), dispatchGenerations(legacy.Entries))
		}
	}
	for _, record := range logs.records(transcriptIndexReadMessage) {
		if record["reason"] == ordinaryDispatchHistory && record["outcome"] == "ok" {
			t.Logf("index receipt: sidecar %v elapsed_ms %v transcript_bytes_read %v metadata_bytes_read %v suffix_bytes %v lines_decoded %v",
				record["sidecar"], record["elapsed_ms"], record["transcript_bytes_read"], record["metadata_bytes_read"], record["suffix_bytes"], record["lines_decoded"])
		}
	}
	if n := len(logs.records("conversation dispatch history index fallback")); n != 1 {
		t.Fatalf("fallback receipts = %d, want 1 (the first send only): %v", n, logs.records("conversation dispatch history index fallback"))
	}
}
