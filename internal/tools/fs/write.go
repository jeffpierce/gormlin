package fs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	it "github.com/jeffpierce/gormlin/internal/tools"
)

const maxWriteHashBytes = 5 * 1024 * 1024

func optionalText(params map[string]interface{}, name string) (string, bool, error) {
	raw, supplied := params[name]
	if !supplied {
		return "", false, nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", true, fmt.Errorf("the %q parameter must be a string", name)
	}
	return value, true, nil
}

// Write is ported from the hash/append/write/read-back path at
// C:/Users/jeffr/projects/gormlin-app/internal/agent/tools/file/file_write.go:24-124.
// The clean-room path resolves relative names against its workspace context,
// checks policy before creating parents, names missing-file hash assertions,
// and omits the post-write hash when a bounded 5 MB read-back is not possible.
func Write(ctx context.Context, params map[string]interface{}) (it.ToolResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rawPath, err := requireString(params, "path")
	if err != nil {
		return it.ToolResult{}, err
	}
	path, err := resolvePath(ctx, rawPath)
	if err != nil {
		return it.ToolResult{}, err
	}
	content := ""
	if raw, ok := params["content"]; ok {
		var valid bool
		content, valid = raw.(string)
		if !valid {
			return it.ToolResult{}, fmt.Errorf("the %q parameter must be a string", "content")
		}
	}
	appendMode, err := optionalBool(params, "append", false)
	if err != nil {
		return it.ToolResult{}, err
	}
	overwrite, err := optionalBool(params, "overwrite", true)
	if err != nil {
		return it.ToolResult{}, err
	}
	_, overwriteSupplied := params["overwrite"]
	expectedHash, hashSupplied, err := optionalText(params, "hash")
	if err != nil {
		return it.ToolResult{}, err
	}
	if appendMode && hashSupplied {
		return it.ToolResult{}, newToolError(CodePath, "append and hash may not be used together; a hash guards replacement, not an append", nil)
	}
	if appendMode && overwriteSupplied {
		return it.ToolResult{}, newToolError(CodePath, "append and overwrite may not be used together; omit overwrite when appending", nil)
	}
	if !overwrite && hashSupplied {
		return it.ToolResult{}, newToolError(CodePath, "hash and overwrite:false may not be used together; a hash guards replacement of existing content", nil)
	}

	slog.Default().DebugContext(ctx, "fs write starting", "module", fsModule, "action", "write", "path", path, "append", appendMode, "overwrite", overwrite)
	// The fs family dispatcher consults Policy.Decide before it invokes any
	// action. Keep this function side-effect free until that caller has returned
	// an allow decision; the first mutation below is MkdirAll.

	// A supplied hash guards overwrite mode only. Reading before MkdirAll keeps
	// a failed assertion against a missing file side-effect free.
	if hashSupplied && !appendMode {
		existing, readErr := os.ReadFile(path)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				slog.Default().WarnContext(ctx, "fs write hash mismatch on missing file", "module", fsModule, "action", "write", "path", path, "expected_hash", expectedHash, "actual_hash", "<missing>", "receipt", true)
				message := fmt.Sprintf("a hash was supplied for %q, but the file does not exist (expected hash %s, actual hash <missing>); no prior content can match", rawPath, expectedHash)
				return it.ToolResult{}, newToolError(CodeHashMismatch, message, readErr)
			}
			slog.Default().ErrorContext(ctx, "fs write hash guard read failed", "module", fsModule, "action", "write", "path", path, "expected_hash", expectedHash, "error", readErr, "receipt", true)
			return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the file %q could not be read to verify the supplied hash", rawPath), readErr)
		}
		actualHash := sha256Hex(existing)
		if !strings.EqualFold(actualHash, expectedHash) {
			message := fmt.Sprintf("the file %q changed before fs.write (expected hash %s, actual hash %s); re-read before overwriting", path, expectedHash, actualHash)
			slog.Default().WarnContext(ctx, "fs write hash mismatch", "module", fsModule, "action", "write", "path", path, "expected_hash", expectedHash, "actual_hash", actualHash, "receipt", true)
			return it.ToolResult{}, newToolError(CodeHashMismatch, message, fmt.Errorf("expected hash %s, actual hash %s", expectedHash, actualHash))
		}
		slog.Default().InfoContext(ctx, "fs write hash guard passed", "module", fsModule, "action", "write", "path", path, "hash", actualHash, "receipt", true)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		slog.Default().ErrorContext(ctx, "fs write parent directory creation failed", "module", fsModule, "action", "write", "path", path, "error", err, "receipt", true)
		return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the directory for %q could not be created", rawPath), err)
	}
	if appendMode {
		file, openErr := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if openErr != nil {
			slog.Default().ErrorContext(ctx, "fs write append open failed", "module", fsModule, "action", "write", "path", path, "error", openErr, "receipt", true)
			return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the file %q could not be opened for appending", rawPath), openErr)
		}
		_, writeErr := file.WriteString(content)
		closeErr := file.Close()
		if writeErr != nil {
			slog.Default().ErrorContext(ctx, "fs write append failed", "module", fsModule, "action", "write", "path", path, "error", writeErr, "receipt", true)
			return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the content could not be appended to %q", rawPath), writeErr)
		}
		if closeErr != nil {
			slog.Default().ErrorContext(ctx, "fs write append close failed", "module", fsModule, "action", "write", "path", path, "error", closeErr, "receipt", true)
			return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the appended file %q could not be closed", rawPath), closeErr)
		}
	} else if !overwrite {
		// O_EXCL is the refusal itself, not a preflight stat followed by a
		// truncating write. A competing creator cannot slip between the check
		// and open, and an existing file's bytes remain untouched.
		file, openErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if openErr != nil {
			if os.IsExist(openErr) {
				slog.Default().WarnContext(ctx, "fs write refused existing file", "module", fsModule, "action", "write", "path", path, "overwrite", false, "receipt", true)
				return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the file %q already exists; overwrite:false refused to replace it", rawPath), openErr)
			}
			return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the file %q could not be created", rawPath), openErr)
		}
		_, writeErr := file.WriteString(content)
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the file %q could not be written", rawPath), errors.Join(writeErr, closeErr))
		}
	} else if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		slog.Default().ErrorContext(ctx, "fs write failed", "module", fsModule, "action", "write", "path", path, "error", err, "receipt", true)
		return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the file %q could not be written", rawPath), err)
	}

	result := map[string]interface{}{"path": rawPath, "written": true, "append": appendMode}
	info, statErr := os.Stat(path)
	if statErr != nil {
		result["hash_omitted"] = true
		slog.Default().WarnContext(ctx, "fs write completed without hash", "module", fsModule, "action", "write", "path", path, "hash_omitted", true, "reason", "stat_failed", "receipt", true)
		return jsonResult(result)
	}
	result["size"] = info.Size()
	if info.Size() > maxWriteHashBytes {
		result["hash_omitted"] = true
		slog.Default().InfoContext(ctx, "fs write completed without hash", "module", fsModule, "action", "write", "path", path, "size", info.Size(), "hash_omitted", true, "reason", "too_large", "receipt", true)
		return jsonResult(result)
	}

	finalHash, omitted, readErr := readBackHash(path)
	if readErr != nil || omitted {
		result["hash_omitted"] = true
		slog.Default().WarnContext(ctx, "fs write completed without hash", "module", fsModule, "action", "write", "path", path, "size", info.Size(), "hash_omitted", true, "reason", readBackReason(readErr, omitted), "receipt", true)
		return jsonResult(result)
	}
	result["hash"] = finalHash
	slog.Default().InfoContext(ctx, "fs write completed", "module", fsModule, "action", "write", "path", path, "size", info.Size(), "append", appendMode, "receipt", true)
	return jsonResult(result)
}

func readBackHash(path string) (string, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", true, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxWriteHashBytes+1))
	if err != nil {
		return "", true, err
	}
	if len(data) > maxWriteHashBytes {
		return "", true, nil
	}
	return sha256Hex(data), false, nil
}

func readBackReason(err error, omitted bool) string {
	if err != nil {
		return "read_back_failed"
	}
	if omitted {
		return "too_large_or_grew"
	}
	return "unknown"
}
