package fs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	it "github.com/jeffpierce/gormlin/internal/tools"
)

const maxReadBytes = 10 * 1024 * 1024

// sha256Hex mirrors the earlier implementation's helper.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// normalizeCRLF applies the earlier edit path's LF normalization.
func normalizeCRLF(value string) string {
	return strings.ReplaceAll(value, "\r\n", "\n")
}

// countLines mirrors the earlier implementation's shared line-count rule.
func countLines(value string) int {
	if value == "" {
		return 0
	}
	count := strings.Count(value, "\n")
	if !strings.HasSuffix(value, "\n") {
		count++
	}
	return count
}

func intParam(params map[string]interface{}, name string, fallback int) (int, error) {
	raw, ok := params[name]
	if !ok {
		return fallback, nil
	}
	switch value := raw.(type) {
	case int:
		return value, nil
	case int64:
		return int(value), nil
	case float64:
		return int(value), nil
	case json.Number:
		parsed, err := value.Int64()
		if err != nil {
			return 0, fmt.Errorf("the %q parameter must be an integer: %w", name, err)
		}
		return int(parsed), nil
	default:
		return 0, fmt.Errorf("the %q parameter must be a number", name)
	}
}

// Read is the plain-text path ported from the earlier implementation's file
// read. It preserves raw-file hashing,
// offset/limit line paging, and the terminating-newline split/re-append rule.
func Read(ctx context.Context, params map[string]interface{}) (it.ToolResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rawPath, err := requireString(params, "path")
	if err != nil {
		return it.ToolResult{}, err
	}
	// An attachment the person put in the composer reads through its host
	// reference, not the filesystem: the digest names a document of this
	// dispatch, so the read is independent of the workspace and folder
	// (read_attachment.go). Every other path keeps this file read unchanged.
	if routed, result, err := attachmentRead(ctx, params, rawPath); routed {
		return result, err
	}
	path, err := resolvePath(ctx, rawPath)
	if err != nil {
		return it.ToolResult{}, err
	}
	// The file is opened once and read from that handle; at the Project tier
	// the handle is confirmed to be inside the read boundary first.
	file, err := OpenRead(ctx, "read", path)
	if err != nil {
		var toolErr *ToolError
		if errors.As(err, &toolErr) {
			return it.ToolResult{}, err
		}
		slog.Default().InfoContext(ctx, "fs read stat failed", "module", fsModule, "action", "read", "path", path, "error", err, "receipt", true)
		return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the file %q could not be found or accessed", rawPath), err)
	}
	slog.Default().DebugContext(ctx, "fs read starting", "module", fsModule, "action", "read", "path", path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		slog.Default().InfoContext(ctx, "fs read stat failed", "module", fsModule, "action", "read", "path", path, "error", err, "receipt", true)
		return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the file %q could not be found or accessed", rawPath), err)
	}
	// A phone photo or a scan is often bigger than any text file; it is scaled down after reading.
	if limit := readLimit(path); info.Size() > limit {
		slog.Default().InfoContext(ctx, "fs read refused oversized file", "module", fsModule, "action", "read", "path", path, "size", info.Size(), "limit", limit, "receipt", true)
		return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the file %q is too large to read (%.1f MB; maximum is %d MB)", rawPath, float64(info.Size())/(1024*1024), limit>>20), nil)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		slog.Default().ErrorContext(ctx, "fs read failed", "module", fsModule, "action", "read", "path", path, "error", err, "receipt", true)
		return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the file %q could not be read", rawPath), err)
	}
	fileHash := sha256Hex(data)
	if decoded, encoding, ok := decodeUTF16Text(data); ok {
		// PowerShell's ">" writes UTF-16LE with a BOM; that is text, not binary.
		slog.Default().InfoContext(ctx, "fs read decoded text", "module", fsModule,
			"operation_id", string(it.ExecutionContextFrom(ctx).OperationID), "decision", "decoded",
			"cause", "utf16_bom", "encoding", encoding, "size_bytes", len(data), "receipt", true)
		data = decoded
	}
	pages, err := pagesParam(params)
	if err != nil {
		return it.ToolResult{}, err
	}
	extractedPDF := false
	if bytes.HasPrefix(data, []byte("%PDF-")) {
		pdfText, pageCount, pdfErr := readPDFText(data, pages)
		if errors.Is(pdfErr, errPDFNoText) {
			if rendered, served, renderErr := readPDFPages(ctx, rawPath, data, pages, fileHash); served {
				return rendered, renderErr
			}
		}
		if pdfErr != nil {
			slog.Default().InfoContext(ctx, "fs read refused PDF", "module", fsModule, "action", "read",
				"operation_id", string(it.ExecutionContextFrom(ctx).OperationID), "size_bytes", len(data), "pages", pageCount, "cause", pdfErr, "receipt", true)
			return it.ToolResult{}, newToolError(CodeBinary, pdfRefusal(rawPath, pdfErr), pdfErr)
		}
		slog.Default().InfoContext(ctx, "fs read extracted PDF text", "module", fsModule, "action", "read",
			"operation_id", string(it.ExecutionContextFrom(ctx).OperationID), "size_bytes", len(data), "pages", pageCount, "text_bytes", len(pdfText), "receipt", true)
		data = []byte(pdfText)
		extractedPDF = true // The parser has already produced text, not a source binary.
	} else if pages != "" {
		return it.ToolResult{}, newToolError(CodePath, "the pages parameter applies to PDF files only", nil)
	}
	if kind, cause, binary := detectBinary(path, data); binary && !extractedPDF {
		if image, served, imageErr := readImage(ctx, rawPath, kind, data, fileHash); served {
			return image, imageErr
		}
		op := it.ExecutionContextFrom(ctx).OperationID
		slog.Default().InfoContext(ctx, "fs read refused binary", "module", fsModule, "operation_id", string(op),
			"decision", "refused_binary", "cause", cause, "detected_type", kind, "size_bytes", len(data), "receipt", true)
		return it.ToolResult{}, newToolError(CodeBinary, binaryReadRefusal(rawPath, kind, int64(len(data))), nil)
	}

	offset, err := intParam(params, "offset", 0)
	if err != nil {
		return it.ToolResult{}, err
	}
	limit, err := intParam(params, "limit", 2000)
	if err != nil {
		return it.ToolResult{}, err
	}
	text := string(data)
	terminated := strings.HasSuffix(text, "\n")
	lines := strings.Split(text, "\n")
	if len(data) == 0 {
		lines = nil
	} else if terminated {
		lines = lines[:len(lines)-1]
	}
	fullLineCount := countLines(text)
	if offset > 0 {
		if offset < len(lines) {
			lines = lines[offset:]
		} else {
			lines = nil
		}
	}
	if limit > 0 && limit < len(lines) {
		lines = lines[:limit]
	}
	truncated := limit > 0 && offset+len(lines) < fullLineCount
	content := strings.Join(lines, "\n")
	if terminated && len(lines) > 0 && offset+len(lines) == fullLineCount {
		content += "\n"
	}
	slog.Default().InfoContext(ctx, "fs read completed", "module", fsModule, "action", "read", "path", path, "lines_returned", len(lines), "total_lines", fullLineCount, "truncated", truncated, "receipt", true)
	return jsonResult(map[string]interface{}{
		"path": rawPath, "content": content, "total_lines": fullLineCount,
		"lines_returned": len(lines), "truncated": truncated, "hash": fileHash,
	})
}
