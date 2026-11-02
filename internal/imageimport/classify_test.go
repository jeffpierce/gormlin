package imageimport

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
)

func importBytes(t *testing.T, s *Service, name string, data []byte) Reply {
	t.Helper()
	ctx := context.Background()
	begin, err := s.Handle(ctx, "owner", Request{Action: "begin", DraftID: "d", RequestID: name, Filename: name, Size: int64(len(data))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Handle(ctx, "owner", Request{Action: "chunk", DraftID: "d", UploadID: begin.UploadID, Data: base64.StdEncoding.EncodeToString(data)}); err != nil {
		t.Fatal(err)
	}
	reply, err := s.Handle(ctx, "owner", Request{Action: "commit", DraftID: "d", UploadID: begin.UploadID})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && reply.State == stateProcessing; i++ {
		time.Sleep(10 * time.Millisecond)
		if reply, err = s.Handle(ctx, "owner", Request{Action: "status", DraftID: "d", UploadID: begin.UploadID}); err != nil {
			t.Fatal(err)
		}
	}
	return reply
}

// Protects what the operator sees when attaching: text and PDF become
// document blocks, and any other type is refused naming the detected type.
func TestImportClassifiesAnyFile(t *testing.T) {
	s := New(context.Background(), &objects.Store{Root: filepath.Join(t.TempDir(), "objects")}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer s.Close()
	md := importBytes(t, s, "notes.md", []byte("# hi\nsome text"))
	if md.State != stateReady || md.Attachment == nil || md.Attachment.Type != "document" || md.Attachment.MediaType != "text/markdown" || md.Attachment.Filename != "notes.md" {
		t.Fatalf("markdown import = %+v %+v", md, md.Attachment)
	}
	pdf := importBytes(t, s, "paper.pdf", []byte("%PDF-1.4\n1 0 obj\n"))
	if pdf.State != stateReady || pdf.Attachment == nil || pdf.Attachment.MediaType != "application/pdf" {
		t.Fatalf("pdf import = %+v", pdf)
	}
	zip := importBytes(t, s, "a.zip", []byte("PK\x03\x04\x14\x00\x00\x00\x08\x00binary"))
	if zip.State != stateFailed || zip.ErrorCode != "ERR-IMAGE-IMPORT-UNSUPPORTED-TYPE" || zip.Error == "" {
		t.Fatalf("zip import = %+v; want typed unsupported_type naming the type", zip)
	}
	t.Log("zip refusal:", zip.Error)
}
