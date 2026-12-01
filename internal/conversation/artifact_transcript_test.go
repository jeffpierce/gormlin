package conversation

import (
	"compress/gzip"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestArtifactTranscriptReadsOriginalInBoundedPages(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{homes: h}
	files, _, err := transcriptFilesForAuthority(ctx, h)
	if err != nil {
		t.Fatal(err)
	}
	c := seam.ConversationCoordinate{ConversationID: "main", HeadID: "known", Generation: 3, StandingAgentID: "agent"}
	path, _, err := files.path("main")
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	prefix := strings.Repeat("x", (32<<10)-1) + "éend"
	if _, err := file.WriteString(prefix); err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(195 << 20); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if got, size, err := store.ArtifactTranscript(ctx, c); err != nil || got != c || size != 195<<20 || files.loads.Load() != 0 {
		t.Fatalf("cold metadata %+v size %d err %v parses %d", got, size, err, files.loads.Load())
	}
	page, more, err := store.ReadArtifactTranscript(ctx, c.ConversationID, 0)
	if err != nil || !more || len(page) != (32<<10)-1 {
		t.Fatalf("UTF-8 page %d %v %v", len(page), more, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	archive, err := files.archivePath("main")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(files.archiveRoot(), 0o700); err != nil {
		t.Fatal(err)
	}
	gz, err := os.Create(archive + gzSuffix)
	if err != nil {
		t.Fatal(err)
	}
	writer := gzip.NewWriter(gz)
	if _, err := writer.Write([]byte(prefix)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if _, size, err := store.ArtifactTranscript(ctx, c); err != nil || size <= 0 || size >= int64(len(prefix)) {
		t.Fatalf("archive stat: %d %v", size, err)
	}
	next, more, err := store.ReadArtifactTranscript(ctx, c.ConversationID, int64(len(page)))
	if err != nil || more || string(next) != "éend" {
		t.Fatalf("archive page %q %v %v", next, more, err)
	}
	if err := os.Remove(archive + gzSuffix); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ReadArtifactTranscript(ctx, c.ConversationID, 0); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted: %v", err)
	}
}
