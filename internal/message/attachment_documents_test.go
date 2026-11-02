package message

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type pdfCapableAdapter struct{ *imageCapableAdapter }

func (pdfCapableAdapter) SupportsPDFInput() bool { return true }

func attachmentBlock(t *testing.T, store *objects.Store, name, mediaType string, data []byte) seam.ContentBlock {
	t.Helper()
	ref, err := store.Put(context.Background(), data, mediaType)
	if err != nil {
		t.Fatal(err)
	}
	return seam.ContentBlock{Type: seam.ContentBlockDocument, URI: store.URI(ref), MediaType: mediaType, Size: ref.Size, Filename: name}
}

// Protects the operator's file attachments: a text file reaches every
// provider as a text block naming the file, and a PDF is hydrated natively
// only where the adapter declares it, otherwise refused at admission.
func TestAttachmentDocumentsMaterializePerProvider(t *testing.T) {
	store := &objects.Store{Root: filepath.Join(t.TempDir(), "objects")}
	text := attachmentBlock(t, store, "notes.md", "text/markdown", []byte("# hello"))
	pdf := attachmentBlock(t, store, "paper.pdf", "application/pdf", []byte("%PDF-1.4 x"))
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{text, pdf}}}}
	a := &Authority{imageObjects: store}

	plain := &imageCapableAdapter{}
	got, err := a.materializeAttachmentDocuments(context.Background(), plain, req)
	if err != nil {
		t.Fatal(err)
	}
	blocks := got.Command.Input.Blocks
	if blocks[0].Type != seam.ContentBlockText || !strings.Contains(blocks[0].Text, `"notes.md"`) || !strings.Contains(blocks[0].Text, "# hello") {
		t.Fatalf("text attachment = %+v; want a text block naming notes.md with its contents", blocks[0])
	}
	if blocks[1].Type != seam.ContentBlockText || !strings.Contains(blocks[1].Text, "paper.pdf") || len(blocks[1].Data) != 0 {
		t.Fatalf("pdf on a no-PDF route = %+v; want a note, no bytes", blocks[1])
	}
	var refusal *imageRefusal
	if err := admitAttachmentDocuments(req.Command.Input, plain); !errors.As(err, &refusal) || refusal.reason != reasonPDFNotAccepted {
		t.Fatalf("admission of a PDF on a no-PDF route = %v; want pdf_input_not_accepted", err)
	}

	native := pdfCapableAdapter{plain}
	got, err = a.materializeAttachmentDocuments(context.Background(), native, req)
	if err != nil {
		t.Fatal(err)
	}
	if b := got.Command.Input.Blocks[1]; b.Type != seam.ContentBlockDocument || len(b.Data) == 0 {
		t.Fatalf("pdf on a native route = %+v; want a hydrated document block", b)
	}
	if req.Command.Input.Blocks[0].Type != seam.ContentBlockDocument || len(req.Command.Input.Blocks[1].Data) != 0 {
		t.Fatal("materialization mutated canonical content")
	}
}
