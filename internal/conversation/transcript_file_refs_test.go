package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReadTranscriptRefUsesNewestCommittedPostingAcrossPlacement(t *testing.T) {
	ctx := context.Background()
	files, id, req := localCommitFixture(t)
	if _, err := commitPairCore(ctx, req); err != nil {
		t.Fatal(err)
	}
	duplicate := req.UserMessage
	duplicate.ConversationID = id
	duplicate.Content = append(duplicate.Content[:0:0], req.UserMessage.Content...)
	if _, _, err := files.AppendMessage(ctx, duplicate, 2, "user", string(seam.NewOpaqueID())); err != nil {
		t.Fatal(err)
	}

	want := operationMessageEntryID(id, req.OperationID, 1, "user")
	ref, err := files.readTranscriptRef(ctx, id, "message", req.UserMessage.MessageID)
	if err != nil || ref.EntryID != want {
		t.Fatalf("message ref = %+v, %v; want newest committed entry %q", ref, err, want)
	}
	result, err := files.readTranscriptRef(ctx, id, "result", req.OperationID)
	if err != nil || ref.TranscriptID != result.TranscriptID || result.EntryID != resultEntryID(id, req.OperationID, 1) {
		t.Fatalf("result ref = %+v, %v; message ref = %+v", result, err, ref)
	}

	if err := files.moveToArchive(id); err != nil {
		t.Fatal(err)
	}
	archived, err := files.archiveView()
	if err != nil {
		t.Fatal(err)
	}
	moved, err := archived.readTranscriptRef(ctx, id, "result", req.OperationID)
	if err != nil || moved != result {
		t.Fatalf("moved placement ref = %+v, %v; want %+v", moved, err, result)
	}
	pin, _, err := archived.acquireTranscriptIndex(ctx, id, transcriptIndexReadOptions{Requirement: transcriptIndexStrict})
	if err != nil {
		t.Fatal(err)
	}
	placement := pin.Metadata().Binding.Identity.Placement
	_ = pin.Close()
	if placement == "" || placement == files.root {
		t.Fatalf("archive placement = %q; want relocated transcript", placement)
	}
}

func TestReadTranscriptRefReturnsTypedRefusalForUnsupportedKind(t *testing.T) {
	files, _, _ := localCommitFixture(t)
	_, err := files.readTranscriptRef(context.Background(), "conversation", "fact", "id")
	var indexErr *transcriptIndexError
	if !errors.As(err, &indexErr) || indexErr.Cause != transcriptIndexUnavailable {
		t.Fatalf("unsupported kind error = %v; want typed unavailable refusal", err)
	}
}
