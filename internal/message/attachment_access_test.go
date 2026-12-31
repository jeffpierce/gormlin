package message

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The host-stamped attachment reader must serve the actual saved bytes of a
// document the dispatch carried, in bounded pieces that say where the next one
// starts, and refuse every other name. These tests use a real objects.Store on
// a temporary root: the bytes are the proof, not a filename or a media type.
func TestAttachmentAccessReadsExactBytesByDigest(t *testing.T) {
	ctx := context.Background()
	store := objects.Store{Root: t.TempDir()}
	payload := []byte("PK\x03\x04 zip bytes \x00\x01\xff and plain text after them")
	ref, err := store.Put(ctx, payload, "application/zip")
	if err != nil {
		t.Fatalf("put attachment: %v", err)
	}
	read := attachmentReaderFor(t, store, attachmentDocumentBlock(store.URI(ref), "bundle.zip", "application/zip", ref.Size))

	// No limit named: one bounded piece, and for a small file that is all of it.
	result, err := read(ctx, ref.Digest, 0, 0)
	whole := readReply(t, result, err)
	if !whole.End || whole.NextOffset != nil {
		t.Fatalf("whole read end=%v next_offset=%v, want end with no next offset", whole.End, whole.NextOffset)
	}
	if whole.Size != ref.Size || whole.Offset != 0 || whole.Encoding != attachmentReadEncoding {
		t.Fatalf("whole read size=%d offset=%d encoding=%q", whole.Size, whole.Offset, whole.Encoding)
	}
	if got := decodeChunk(t, whole); !bytes.Equal(got, payload) {
		t.Fatalf("whole read served %q, want the exact saved bytes %q", got, payload)
	}

	// Paging with a small limit must reconstruct the identical bytes.
	var walked []byte
	for offset, pieces := 0, 0; ; pieces++ {
		if pieces > len(payload)+1 {
			t.Fatalf("paging did not end after %d pieces", pieces)
		}
		result, err := read(ctx, ref.Digest, offset, 5)
		reply := readReply(t, result, err)
		chunk := decodeChunk(t, reply)
		if len(chunk) > 5 || reply.Length != len(chunk) {
			t.Fatalf("piece length=%d chunk=%d, want at most 5 and matching", reply.Length, len(chunk))
		}
		walked = append(walked, chunk...)
		if reply.End {
			if reply.NextOffset != nil {
				t.Fatalf("last piece carries next_offset %d", *reply.NextOffset)
			}
			break
		}
		if reply.NextOffset == nil || *reply.NextOffset != reply.Offset+int64(len(chunk)) {
			t.Fatalf("piece at %d says next_offset %v, want %d", reply.Offset, reply.NextOffset, reply.Offset+int64(len(chunk)))
		}
		offset = int(*reply.NextOffset)
	}
	if !bytes.Equal(walked, payload) {
		t.Fatalf("paged bytes %q differ from the saved bytes %q", walked, payload)
	}

	// A limit above the per-call bound is clamped, never obeyed.
	result, err = read(ctx, ref.Digest, 0, 1<<20)
	pinned := readReply(t, result, err)
	if pinned.Length > tools.AttachmentReadMaxBytes {
		t.Fatalf("limit 1 MiB served %d bytes, want at most %d", pinned.Length, tools.AttachmentReadMaxBytes)
	}
}

func TestAttachmentAccessOnlyServesDocumentsTheDispatchCarried(t *testing.T) {
	ctx := context.Background()
	store := objects.Store{Root: t.TempDir()}
	main, err := store.Put(ctx, []byte("command attachment"), "text/plain")
	if err != nil {
		t.Fatalf("put command attachment: %v", err)
	}
	inbox, err := store.Put(ctx, []byte("inbox attachment"), "text/markdown")
	if err != nil {
		t.Fatalf("put inbox attachment: %v", err)
	}
	replay, err := store.Put(ctx, []byte("replayed attachment"), "text/csv")
	if err != nil {
		t.Fatalf("put replayed attachment: %v", err)
	}
	unattached, err := store.Put(ctx, []byte("never attached"), "text/plain")
	if err != nil {
		t.Fatalf("put unattached object: %v", err)
	}

	job := &dispatchJob{op: &opState{}, cmd: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{
		attachmentDocumentBlock(store.URI(main), "notes.txt", "text/plain", main.Size)}}}}
	job.inboxBoundaryBatch = []seam.InboxItem{{Origin: seam.InboxOriginOperator, Content: seam.Content{Blocks: []seam.ContentBlock{
		attachmentDocumentBlock(store.URI(inbox), "todo.md", "text/markdown", inbox.Size)}}}}
	job.working = &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{
			attachmentDocumentBlock(store.URI(replay), "rows.csv", "text/csv", replay.Size)}}},
		{Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{
			Type: seam.ContentBlockText, Text: "I made a note"}}}},
	}}
	read := (&Authority{imageObjects: store, log: slog.New(slog.NewTextHandler(io.Discard, nil))}).attachmentAccess(job)

	for ref, want := range map[objects.Ref]string{
		main:   "command attachment",
		inbox:  "inbox attachment",
		replay: "replayed attachment",
	} {
		result, err := read(ctx, ref.Digest, 0, 0)
		if got := decodeChunk(t, readReply(t, result, err)); string(got) != want {
			t.Fatalf("read of %s served %q, want %q", ref.Digest[:8], got, want)
		}
	}

	// An object that exists in the same store but no dispatch carried is not
	// readable: the digest alone is not authority.
	result, err := read(ctx, unattached.Digest, 0, 0)
	refused := readRefused(t, result, err)
	if !bytes.Contains([]byte(refused.Content), []byte("not a document this turn attached")) {
		t.Fatalf("unattached object refused with %q", refused.Content)
	}
	// A path, a name or a wrong-case digest is a refusal, never a lookup.
	for _, argument := range []string{"../../secrets.txt", "C:/Users/person/file.zip", "attachment:" + main.Digest, "A" + main.Digest[1:]} {
		result, err := read(ctx, argument, 0, 0)
		refused := readRefused(t, result, err)
		if !refused.IsError || refused.Failure == nil || refused.Failure.Kind != tools.FailureRefused {
			t.Fatalf("%q was not refused with a typed cause: %+v", argument, refused)
		}
	}
	// An offset past the end is refused; the exact end is an empty last piece.
	result, err = read(ctx, main.Digest, int(main.Size)+1, 0)
	readRefused(t, result, err)
	result, err = read(ctx, main.Digest, int(main.Size), 0)
	tail := readReply(t, result, err)
	if tail.Length != 0 || !tail.End {
		t.Fatalf("tail read length=%d end=%v, want an empty end", tail.Length, tail.End)
	}
}

func attachmentDocumentBlock(uri, filename, mediaType string, size int64) seam.ContentBlock {
	return seam.ContentBlock{Type: seam.ContentBlockDocument, URI: uri, Filename: filename, MediaType: mediaType, Size: size}
}

func attachmentReaderFor(t *testing.T, store objects.Store, block seam.ContentBlock) func(context.Context, string, int, int) (tools.ToolResult, error) {
	t.Helper()
	authority := &Authority{imageObjects: store, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	job := &dispatchJob{op: &opState{}, cmd: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{block}}}}
	return authority.attachmentAccess(job)
}

func readReply(t *testing.T, result tools.ToolResult, err error) attachmentReadReply {
	t.Helper()
	if err != nil {
		t.Fatalf("read attachment: %v", err)
	}
	if result.IsError {
		t.Fatalf("read attachment was refused: %s", result.Content)
	}
	var reply attachmentReadReply
	if err := json.Unmarshal([]byte(result.Content), &reply); err != nil {
		t.Fatalf("attachment reply is not JSON: %v (%s)", err, result.Content)
	}
	return reply
}

func readRefused(t *testing.T, result tools.ToolResult, err error) tools.ToolResult {
	t.Helper()
	if err != nil {
		t.Fatalf("refused read returned an error instead of a result: %v", err)
	}
	if !result.IsError || result.Content == "" {
		t.Fatalf("read was not refused: %+v", result)
	}
	return result
}

func decodeChunk(t *testing.T, reply attachmentReadReply) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(reply.Data)
	if err != nil {
		t.Fatalf("attachment data is not base64: %v", err)
	}
	if len(data) != reply.Length {
		t.Fatalf("attachment says length=%d but carries %d bytes", reply.Length, len(data))
	}
	return data
}

func TestAttachmentAccessRefreshCanonicalUserDocuments(t *testing.T) {
	ctx := context.Background()
	store := objects.Store{Root: t.TempDir()}
	history, err := store.Put(ctx, []byte("history bytes"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	queued, err := store.Put(ctx, []byte("queued bytes"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	assistant, err := store.Put(ctx, []byte("assistant bytes"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	job := &dispatchJob{op: &opState{}}
	read := (&Authority{imageObjects: store}).attachmentAccess(job)
	block := func(ref objects.Ref) seam.ContentBlock {
		return attachmentDocumentBlock(store.URI(ref), "file.txt", "text/plain", ref.Size)
	}
	req := seam.DispatchRequest{History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.Content{Blocks: []seam.ContentBlock{block(history)}}, Response: &seam.Content{Blocks: []seam.ContentBlock{block(assistant)}}}}}, WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{block(queued)}}}, {Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{block(assistant)}}}}}}
	job.attachmentAccessSet.refresh(req)
	for ref, want := range map[objects.Ref]string{history: "history bytes", queued: "queued bytes"} {
		result, err := read(ctx, ref.Digest, 0, 0)
		if got := string(decodeChunk(t, readReply(t, result, err))); got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	result, err := read(ctx, assistant.Digest, 0, 0)
	readRefused(t, result, err)
}

func TestAttachmentAccessRefusesChangedObject(t *testing.T) {
	ctx := context.Background()
	store := objects.Store{Root: t.TempDir()}
	ref, err := store.Put(ctx, []byte("original"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	read := attachmentReaderFor(t, store, attachmentDocumentBlock(store.URI(ref), "file.txt", "text/plain", ref.Size))
	path, err := store.Path(ref)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"replaced", "short"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		result, err := read(ctx, ref.Digest, 0, 0)
		refused := readRefused(t, result, err)
		if refused.Failure == nil || refused.Failure.Cause.Type != "attachment_unreadable" || !bytes.Contains([]byte(refused.Content), []byte(objects.CodeCorrupt)) {
			t.Fatalf("changed object refusal: %+v", refused)
		}
	}
}
