package mcpresult

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReadAlignsPageStartAndEndToRuneBoundaries(t *testing.T) {
	store := objects.Store{Root: filepath.Join(t.TempDir(), "objects")}
	data := []byte("A🙂B")
	ref, err := store.Put(context.Background(), data, "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	artifact := seam.ToolResultArtifactRef{URI: store.URI(ref), MediaType: ref.MediaType, Size: ref.Size, SHA256: ref.Digest}
	mapper := Mapper{Objects: store}

	first, err := mapper.Read(context.Background(), seam.ToolResultReadRequest{Artifact: artifact, OffsetBytes: 0, MaxBytes: 3})
	if err != nil {
		t.Fatal(err)
	}
	if first.OffsetBytes != 0 || first.ReturnedBytes != 1 || first.NextOffset != 1 || !utf8.ValidString(first.Text) {
		t.Fatalf("first page split a rune: %+v", first)
	}

	fromInsideRune, err := mapper.Read(context.Background(), seam.ToolResultReadRequest{Artifact: artifact, OffsetBytes: 2, MaxBytes: 4})
	if err != nil {
		t.Fatal(err)
	}
	if fromInsideRune.OffsetBytes != 1 || fromInsideRune.ReturnedBytes != 4 || fromInsideRune.NextOffset != 5 ||
		!utf8.ValidString(fromInsideRune.Text) || !strings.Contains(fromInsideRune.Text, "🙂") {
		t.Fatalf("inside-rune offset was not aligned to the rune start: %+v", fromInsideRune)
	}
}
