package fs

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	it "github.com/jeffpierce/gormlin/internal/tools"
)

// A file the person put in the composer is read through fs.read by the host
// reference attachment:<digest>: the digest the dispatch was stamped with, never
// a filesystem path and never a bare object id. The bytes come from the
// host-stamped reader (tools.ExecutionContext.ReadAttachment), so the read works
// in every folder and in Project mode, and cannot name a file the dispatch does
// not carry.
const (
	attachmentPrefix = "attachment:"
	// defaultAttachmentReadBytes is the page an attachment read returns when the
	// call names no limit; maxAttachmentReadBytes is the largest page it may ask
	// for. Both count bytes, not lines, and the read never returns more.
	defaultAttachmentReadBytes = 32768
	maxAttachmentReadBytes     = 65536
)

// attachmentRead routes an attachment: path to the host reader before any
// filesystem resolution. routed is false for an ordinary path, which then keeps
// the unchanged file read.
func attachmentRead(ctx context.Context, params map[string]any, rawPath string) (bool, it.ToolResult, error) {
	digest, ok := attachmentDigest(rawPath)
	if ok {
		result, err := readAttachmentPath(ctx, params, rawPath, digest)
		return true, result, err
	}
	if !strings.HasPrefix(rawPath, attachmentPrefix) {
		return false, it.ToolResult{}, nil
	}
	operation := it.ExecutionContextFrom(ctx).OperationID
	slog.Default().InfoContext(ctx, "fs read refused attachment", "module", fsModule, "action", "read",
		"operation_id", string(operation), "decision", "refused", "cause", "attachment_reference_malformed",
		"reference_length", len(rawPath), "receipt", true)
	return true, it.ToolResult{}, newToolError(CodePath, fmt.Sprintf(
		"the attachment reference %q is not valid: it must be attachment: followed by the 64-character lower-case hex digest the host provided with the file", rawPath), nil)
}

// attachmentDigest reports whether rawPath is exactly attachment:<digest>, where
// digest is 64 lower-case hex characters, and returns that digest alone.
func attachmentDigest(rawPath string) (string, bool) {
	if !strings.HasPrefix(rawPath, attachmentPrefix) {
		return "", false
	}
	digest := rawPath[len(attachmentPrefix):]
	if len(digest) != 64 {
		return "", false
	}
	for _, character := range digest {
		if (character < '0' || character > '9') && (character < 'a' || character > 'f') {
			return "", false
		}
	}
	return digest, true
}

// readAttachmentPath asks the host reader for one bounded page. offset and limit
// are byte coordinates: the default page is 32768 bytes and no request returns
// more than 65536, whether the resolver implementation bounds it or this does.
func readAttachmentPath(ctx context.Context, params map[string]any, rawPath, digest string) (it.ToolResult, error) {
	execution := it.ExecutionContextFrom(ctx)
	if execution.ReadAttachment == nil {
		slog.Default().InfoContext(ctx, "fs read refused attachment", "module", fsModule, "action", "read",
			"operation_id", string(execution.OperationID), "decision", "refused", "cause", "attachment_resolver_missing",
			"digest", digest, "receipt", true)
		return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf(
			"the attachment %q cannot be read in this turn: this call has no attachment reader", rawPath), nil)
	}
	offset, err := intParam(params, "offset", 0)
	if err != nil {
		return it.ToolResult{}, err
	}
	limit, err := intParam(params, "limit", defaultAttachmentReadBytes)
	if err != nil {
		return it.ToolResult{}, err
	}
	requested := limit
	if offset < 0 {
		offset = 0
	}
	clamped := false
	switch {
	case limit <= 0:
		// Nonpositive means "no cap" for a file read; an attachment always
		// returns a bounded page, so it means the default one.
		limit = defaultAttachmentReadBytes
	case limit > maxAttachmentReadBytes:
		limit = maxAttachmentReadBytes
		clamped = true
	}
	slog.Default().InfoContext(ctx, "fs read attachment", "module", fsModule, "action", "read",
		"operation_id", string(execution.OperationID), "decision", "attachment_bytes", "cause", "host_attachment_resolver",
		"digest", digest, "offset_bytes", offset, "limit_bytes", limit, "requested_limit_bytes", requested,
		"clamped", clamped, "receipt", true)
	return execution.ReadAttachment(ctx, digest, offset, limit)
}
