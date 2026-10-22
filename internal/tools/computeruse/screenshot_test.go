package computeruse

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestScreenshotBlockPublishesCanonicalImmutableImage(t *testing.T) {
	ctx := context.Background()
	store := &objects.Store{Root: filepath.Join(t.TempDir(), "objects")}
	png := []byte("\x89PNG\r\n\x1a\nfixture")

	block, err := screenshotBlock(ctx, store, "call-123", png)
	if err != nil {
		t.Fatal(err)
	}
	if block.Type != tools.BlockTypeImage || block.MediaType != "image/png" {
		t.Fatalf("unexpected image metadata: %#v", block)
	}
	if block.URI == "" || block.Filename != "call-123.png" || block.Size != int64(len(png)) || len(block.Data) != 0 {
		t.Fatalf("image block is not canonical: %#v", block)
	}
	ref, err := store.Put(ctx, png, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if got := store.URI(ref); block.URI != got {
		t.Fatalf("URI = %q, want %q", block.URI, got)
	}
	stored, err := store.Read(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, png) {
		t.Fatalf("immutable object bytes = %q, want %q", stored, png)
	}
}

func TestScreenshotBlockRejectsMissingStore(t *testing.T) {
	_, err := screenshotBlock(context.Background(), nil, "call", []byte("png"))
	if !errors.Is(err, errScreenshotStoreUnavailable) {
		t.Fatalf("error = %v, want missing-store error", err)
	}
}
