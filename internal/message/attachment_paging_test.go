package message

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolfs "github.com/jeffpierce/gormlin/internal/tools/fs"
)

func TestProjectRegistryReadsReplayedAttachment(t *testing.T) {
	ctx := context.Background()
	store := objects.Store{Root: t.TempDir()}
	payload := []byte("real replayed attachment bytes")
	ref, err := store.Put(ctx, payload, "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := store.Put(ctx, []byte("foreign"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	job := &dispatchJob{op: &opState{}}
	reader := (&Authority{imageObjects: store}).attachmentAccess(job)
	block := attachmentDocumentBlock(store.URI(ref), "replay.txt", "text/plain", ref.Size)
	job.attachmentAccessSet.refresh(seam.DispatchRequest{History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.Content{Blocks: []seam.ContentBlock{block}}}}}})
	execution := tools.ExecutionContext{OperationID: "op-attachment", ReadAttachment: reader,
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}, WorkspaceRoot: t.TempDir()}
	execution.CurrentAccess = func() (tools.Access, error) {
		return tools.Access{Tier: execution.PermissionTier, WorkspaceRoot: execution.WorkspaceRoot, FolderError: errors.New("folder unavailable")}, nil
	}
	ctx = tools.WithExecutionContext(ctx, execution)
	registry := tools.NewRegistry()
	registry.RegisterRich(toolfs.FamilyDefinition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		return toolfs.Dispatch(ctx, nil, call.Arguments)
	})
	call := func(digest string) (tools.ToolResult, error) {
		args, err := json.Marshal(map[string]any{"action": "read", "path": "attachment:" + digest, "offset": 5, "limit": 8})
		if err != nil {
			t.Fatal(err)
		}
		return registry.Run(ctx, tools.ToolCall{ID: "attachment-read", Name: "fs", Arguments: args})
	}
	result, err := call(ref.Digest)
	reply := readReply(t, result, err)
	if got := decodeChunk(t, reply); !bytes.Equal(got, payload[5:13]) {
		t.Fatalf("range=%q", got)
	}
	result, err = call(foreign.Digest)
	readRefused(t, result, err)
}

func TestStableAttachmentDetectsReplacementAndMissing(t *testing.T) {
	ctx := context.Background()
	store := objects.Store{Root: t.TempDir()}
	ref, err := store.Put(ctx, []byte("original"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	f, check, err := openStableAttachment(ctx, store, ref)
	if err != nil {
		t.Fatal(err)
	}
	path, err := store.Path(ref)
	if err != nil {
		t.Fatal(err)
	}
	// Rename the opened object before replacing it, avoiding writes to the open file on Windows.
	if err := os.Rename(path, path+".old"); err != nil {
		f.Close()
		t.Skipf("cannot rename an open file on this platform: %v", err)
	}
	if err := os.WriteFile(path, []byte("replaced"), 0600); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := check(); err == nil {
		f.Close()
		t.Fatal("replacement was not detected")
	}
	f.Close()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	_, _, err = openStableAttachment(ctx, store, ref)
	var objectErr *objects.Error
	if !errors.As(err, &objectErr) || objectErr.Code != objects.CodeMissing {
		t.Fatalf("missing: %v", err)
	}
}
