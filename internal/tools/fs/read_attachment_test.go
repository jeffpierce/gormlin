package fs

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	it "github.com/jeffpierce/gormlin/internal/tools"
)

const attachmentTestDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type attachmentCall struct {
	digest string
	offset int
	limit  int
	calls  int
}

// withAttachmentReader stamps a reader that records its arguments, exactly the
// way the dispatch does, and returns a result naming the digest.
func withAttachmentReader(call *attachmentCall) context.Context {
	return it.WithExecutionContext(context.Background(), it.ExecutionContext{
		OperationID: "op-attachment",
		ReadAttachment: func(_ context.Context, digest string, offset, limit int) (it.ToolResult, error) {
			call.digest, call.offset, call.limit, call.calls = digest, offset, limit, call.calls+1
			return it.JSONResult(map[string]any{"digest": digest, "offset_bytes": offset, "limit_bytes": limit})
		},
	})
}

// gormlin_bugs:819: an attachment the person put in the composer reads by its
// host reference, in bytes, and never through the filesystem.
func TestReadRoutesAttachmentReferenceToHostReader(t *testing.T) {
	call := &attachmentCall{}
	result, err := Read(withAttachmentReader(call), map[string]interface{}{"path": it.AttachmentPrefix + attachmentTestDigest})
	if err != nil {
		t.Fatalf("attachment read returned an error: %v", err)
	}
	if call.calls != 1 || call.digest != attachmentTestDigest || call.offset != 0 || call.limit != it.AttachmentReadDefaultBytes {
		t.Fatalf("the reader must get the digest only and the default byte page: %+v", call)
	}
	got := resultMap(t, result.Content)
	if got["digest"] != attachmentTestDigest || got["limit_bytes"] != float64(it.AttachmentReadDefaultBytes) {
		t.Fatalf("the result must be the reader's own result: %v", got)
	}
}

func TestReadForwardsAttachmentBytePageAndBoundsIt(t *testing.T) {
	cases := []struct {
		name       string
		params     map[string]interface{}
		wantOffset int
		wantLimit  int
	}{
		{name: "explicit page", params: map[string]interface{}{"offset": 4096, "limit": 8192}, wantOffset: 4096, wantLimit: 8192},
		{name: "negative offset starts at zero", params: map[string]interface{}{"offset": -7, "limit": 1}, wantOffset: 0, wantLimit: 1},
		{name: "zero limit means the default page", params: map[string]interface{}{"limit": 0}, wantLimit: it.AttachmentReadDefaultBytes},
		{name: "limit is capped", params: map[string]interface{}{"offset": 10, "limit": 1 << 20}, wantOffset: 10, wantLimit: it.AttachmentReadMaxBytes},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			call := &attachmentCall{}
			params := map[string]interface{}{"path": it.AttachmentPrefix + attachmentTestDigest}
			for key, value := range testCase.params {
				params[key] = value
			}
			if _, err := Read(withAttachmentReader(call), params); err != nil {
				t.Fatalf("attachment read returned an error: %v", err)
			}
			if call.calls != 1 || call.offset != testCase.wantOffset || call.limit != testCase.wantLimit {
				t.Fatalf("want offset %d limit %d, reader got %+v", testCase.wantOffset, testCase.wantLimit, call)
			}
		})
	}
	if it.AttachmentReadMaxBytes != 65536 || it.AttachmentReadDefaultBytes != 32768 {
		t.Fatalf("the contract's byte bounds changed: default %d max %d", it.AttachmentReadDefaultBytes, it.AttachmentReadMaxBytes)
	}
}

func TestReadRefusesAttachmentWithoutReader(t *testing.T) {
	// No ExecutionContext at all is the case a caller outside the dispatch path
	// hits; it must say why rather than fall through to the filesystem.
	_, err := Read(context.Background(), map[string]interface{}{"path": it.AttachmentPrefix + attachmentTestDigest})
	if err == nil {
		t.Fatal("an attachment read with no reader must be refused")
	}
	if !strings.Contains(err.Error(), "no attachment reader") {
		t.Fatalf("the refusal must name the missing reader: %v", err)
	}
	var toolErr *Error
	if !errors.As(err, &toolErr) || toolErr.Code != CodePath {
		t.Fatalf("the refusal must be a typed path error: %v", err)
	}
}

func TestReadRefusesMalformedAttachmentReference(t *testing.T) {
	for _, rawPath := range []string{
		it.AttachmentPrefix + strings.ToUpper(attachmentTestDigest),
		it.AttachmentPrefix + attachmentTestDigest[:63],
		it.AttachmentPrefix,
	} {
		call := &attachmentCall{}
		_, err := Read(withAttachmentReader(call), map[string]interface{}{"path": rawPath})
		if err == nil || !strings.Contains(err.Error(), "lower-case hex digest") {
			t.Fatalf("%q must be refused with the reference shape: %v", rawPath, err)
		}
		if call.calls != 0 {
			t.Fatalf("%q must not reach the attachment reader", rawPath)
		}
	}
}

// An ordinary path keeps the file read: it is resolved against the workspace
// root and never routed to the attachment reader.
func TestReadKeepsOrdinaryPathsOnTheFileRead(t *testing.T) {
	call := &attachmentCall{}
	_, err := Read(withAttachmentReader(call), map[string]interface{}{"path": "notes.txt"})
	if call.calls != 0 {
		t.Fatal("an ordinary path must not reach the attachment reader")
	}
	if err == nil || strings.Contains(err.Error(), "attachment") {
		t.Fatalf("an ordinary path must keep the unchanged file read (no workspace root here): %v", err)
	}
}

// Project admission must reach the real fs handler for a virtual handle.
func TestProjectRegistryReadsAttachment(t *testing.T) {
	call := &attachmentCall{}
	ctx := withAttachmentReader(call)
	execution := it.ExecutionContextFrom(ctx)
	execution.PermissionTier = seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}
	execution.WorkspaceRoot = t.TempDir()
	execution.CurrentAccess = func() (it.Access, error) {
		return it.Access{Tier: execution.PermissionTier, WorkspaceRoot: execution.WorkspaceRoot, FolderError: errors.New("folder unavailable")}, nil
	}
	ctx = it.WithExecutionContext(ctx, execution)
	registry := it.NewRegistry()
	registry.RegisterRich(FamilyDefinition(), func(ctx context.Context, call it.ToolCall) (it.ToolResult, error) {
		return Dispatch(ctx, nil, call.Arguments)
	})
	args, err := json.Marshal(map[string]any{"action": "read", "path": it.AttachmentPrefix + attachmentTestDigest})
	if err != nil {
		t.Fatal(err)
	}
	result, err := registry.Run(ctx, it.ToolCall{ID: "attachment-read", Name: "fs", Arguments: args})
	if err != nil || result.IsError || call.calls != 1 {
		t.Fatalf("project registry result=%+v err=%v calls=%d", result, err, call.calls)
	}
}
