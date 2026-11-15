package palace

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type detachedMemoryDenyHTTP struct{ attempts atomic.Int32 }

func (d *detachedMemoryDenyHTTP) RoundTrip(*http.Request) (*http.Response, error) {
	d.attempts.Add(1)
	return nil, errors.New("network forbidden in detached memory fixture")
}

// This exercises the Store's returned values, not the separately borrowed
// read-only View API. All paths are in a temporary directory.
func TestDetachedMemoryReadsDoNotMutateStore(t *testing.T) {
	deny := &detachedMemoryDenyHTTP{}
	priorTransport, priorClient := http.DefaultTransport, http.DefaultClient
	http.DefaultTransport, http.DefaultClient = deny, &http.Client{Transport: deny}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = priorTransport, priorClient })

	ctx, dir := context.Background(), t.TempDir()
	store, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	stamp := seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: "synthetic-writer",
		OperationID: "detached-copy", UsageAttemptID: "attempt", Model: "fixture", Route: "fixture-route"}
	written, err := store.Set(seam.WithWriter(ctx, stamp), "main", seam.PalaceMemory{
		MemoryType: "note", Subject: "detached copy", Content: "temporary synthetic content",
		Keywords: []string{"keyword-a", "keyword-b"}, Tags: []string{"tag-a", "tag-b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.CurrentGeneration(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	snapshotPath := filepath.Join(dir, "main.gob")
	journalPath := filepath.Join(dir, "main.gob.wal")
	snapshotBefore, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	journalBefore, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatal(err)
	}

	read, err := store.Get(ctx, "main", written.ID)
	if err != nil || read.CreatedBy == nil || read.UpdatedBy == nil {
		t.Fatalf("Get returned missing writer stamps: %+v, %v", read, err)
	}
	read.CreatedBy.Principal = "tampered-created"
	read.UpdatedBy.Model = "tampered-updated"
	read.Keywords[0], read.Tags[0] = "tampered-get-keyword", "tampered-get-tag"

	recent, err := store.Recent(ctx, "main", 50)
	if err != nil || len(recent) != 1 || recent[0].WrittenBy == nil {
		t.Fatalf("Recent returned missing memory or writer: %+v, %v", recent, err)
	}
	recent[0].Keywords[0], recent[0].Tags[0] = "tampered-recent-keyword", "tampered-recent-tag"
	recent[0].WrittenBy.Principal = "tampered-recent-writer"

	assertOriginal := func(got Memory, where string) {
		t.Helper()
		if got.CreatedBy == nil || *got.CreatedBy != stamp || got.UpdatedBy == nil || *got.UpdatedBy != stamp ||
			!reflect.DeepEqual(got.Keywords, []string{"keyword-a", "keyword-b"}) ||
			!reflect.DeepEqual(got.Tags, []string{"tag-a", "tag-b"}) {
			t.Fatalf("%s returned mutated cached state: %+v", where, got)
		}
	}
	current, err := store.Get(ctx, "main", written.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertOriginal(current, "fresh Get")
	currentRecent, err := store.Recent(ctx, "main", 50)
	if err != nil || len(currentRecent) != 1 || !reflect.DeepEqual(currentRecent[0].Keywords, []string{"keyword-a", "keyword-b"}) ||
		!reflect.DeepEqual(currentRecent[0].Tags, []string{"tag-a", "tag-b"}) || currentRecent[0].WrittenBy == nil || currentRecent[0].WrittenBy.WriterStamp != stamp {
		t.Fatalf("fresh Recent returned mutated cached state: %+v, %v", currentRecent, err)
	}
	after, err := store.CurrentGeneration(ctx, "main")
	if err != nil || after != before {
		t.Fatalf("generation changed without a Store write: before=%+v after=%+v err=%v", before, after, err)
	}
	snapshotAfter, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	journalAfter, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(snapshotBefore, snapshotAfter) || !bytes.Equal(journalBefore, journalAfter) {
		t.Fatal("snapshot or journal bytes changed while reading and mutating returned copies")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	diskRead, err := reopened.Get(ctx, "main", written.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertOriginal(diskRead, "reopened Get")
	if attempts := deny.attempts.Load(); attempts != 0 {
		t.Fatalf("fixture attempted %d denied default HTTP requests", attempts)
	}
}
