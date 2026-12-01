package artifact

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
)

func TestLegacyKindsAndReceiptFieldBounds(t *testing.T) {
	got, _ := sniff([]byte("graph TD\n A[Hello, world]-->B"), "", "", "mermaid", "")
	if got.family != "mermaid" {
		t.Fatalf("legacy mermaid became %s", got.family)
	}
	plain, _ := sniff([]byte("ordinary prose, with commas"), "", "", "markdown", "")
	if plain.family != "markdown" {
		t.Fatalf("legacy markdown became %s", plain.family)
	}
	v := Version{Title: strings.Repeat("<", 200), Filename: strings.Repeat("<", 255), Language: strings.Repeat("<", 64), Family: "code", MediaType: "text/plain", Digest: strings.Repeat("a", 64), URI: "gormlin-objects://sha256/aa/bb/" + strings.Repeat("a", 64), Conversation: "c", Author: "a", Operation: "o", CreatedAt: "2026-11-30T00:00:00Z"}
	b, err := json.Marshal(receipt(strings.Repeat("a", 32), 1, v))
	if err != nil || len(b) >= 2048 {
		t.Fatalf("receipt escaped size=%d err=%v", len(b), err)
	}
	if MaxContent != 1<<20 || MaxFile != 128<<20 || objects.MaxSize != 32<<20 {
		t.Fatalf("artifact/global limits=%d/%d/%d", MaxContent, MaxFile, objects.MaxSize)
	}
	if err := validate(strings.Repeat("界", 100), "text", 1); err != nil {
		t.Fatalf("title byte-counted instead of rune-counted: %v", err)
	}
}

func TestTitleFromLongFilenameIsBounded(t *testing.T) {
	ctx, s := testContext(""), testStore(t)
	name := strings.Repeat("x", 220) + ".md"
	result := call(t, s, ctx, map[string]any{"action": "create", "filename": name, "content": "# note"})
	if result.IsError {
		t.Fatal(result.Content)
	}
	var got Receipt
	if err := json.Unmarshal([]byte(result.Content), &got); err != nil {
		t.Fatal(err)
	}
	if len([]rune(got.Title)) > 200 || got.Title != strings.Repeat("x", 200) {
		t.Fatalf("derived title length/value=%d/%q", len([]rune(got.Title)), got.Title)
	}
}

func TestReceiptGetDoesNotReadObject(t *testing.T) {
	s := testStore(t)
	doc, err := s.CreateBytes(context.Background(), strings.Repeat("b", 32), "Binary", "file", "application/octet-stream", "x.bin", "", []byte("x"), "conversation", "agent", "op")
	if err != nil {
		t.Fatal(err)
	}
	path, _ := s.Objects.Path(objects.Ref{Digest: doc.Digest, MediaType: doc.MediaType, Size: doc.Size})
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(context.Background(), strings.Repeat("b", 32), 1)
	if err != nil || got.Digest != doc.Digest {
		t.Fatalf("manifest receipt needed object: %+v %v", got, err)
	}
}
