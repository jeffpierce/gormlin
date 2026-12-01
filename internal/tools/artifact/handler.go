package artifact

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	fsactions "github.com/jeffpierce/gormlin/internal/tools/fs"
)

type request struct {
	Action         string  `json:"action"`
	ID             string  `json:"id,omitempty"`
	Version        int     `json:"version,omitempty"`
	Title          string  `json:"title,omitempty"`
	Kind           string  `json:"kind,omitempty"`
	Family         string  `json:"family,omitempty"`
	Filename       string  `json:"filename,omitempty"`
	Language       string  `json:"language,omitempty"`
	Content        *string `json:"content,omitempty"`
	Path           string  `json:"path,omitempty"`
	IncludeContent bool    `json:"include_content,omitempty"`
	Offset         int     `json:"offset,omitempty"`
	Limit          int     `json:"limit,omitempty"`
}

var warnedStoreFailure atomic.Bool

func Handler(store *Store) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		var req request
		if len(call.Arguments) > 8*MaxContent+4096 {
			return tools.ToolResult{}, typed("ERR-ARTIFACT-OVERSIZE", "Text artifact request exceeds 1 MiB.")
		}
		decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "Artifact request is malformed.")
		}
		if decoder.Decode(&struct{}{}) != io.EOF {
			return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "Artifact request must contain one JSON object.")
		}
		x := tools.ExecutionContextFrom(ctx)
		conversation := string(x.ConversationTarget.ConversationID)
		author := string(x.StandingAgentID)
		operation := string(x.OperationID)
		if conversation == "" || author == "" || operation == "" {
			return tools.ToolResult{}, typed("ERR-ARTIFACT-CONTEXT", "Artifact requests need an accepted conversation, agent, and operation identity.")
		}
		switch req.Action {
		case "create", "update":
			if (req.Content == nil) == (req.Path == "") {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "Provide exactly one of content or path.")
			}
			data, source, sourceName, err := readSource(ctx, req)
			if err != nil {
				return tools.ToolResult{}, err
			}
			if int64(len(data)) > MaxFile {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-OVERSIZE", "File exceeds 128 MiB.")
			}
			if source == "content" && !utf8.Valid(data) {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "Text content must be valid UTF-8.")
			}
			if source == "content" && len(data) > MaxContent {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-OVERSIZE", "Text content exceeds 1 MiB.")
			}
			d, overridden := sniff(data, firstNonEmpty(req.Filename, sourceName), req.Family, req.Kind, req.Language)
			if source == "content" && !textFamily(d.family) && !(d.family == "spreadsheet" && (d.mediaType == "text/csv" || d.mediaType == "text/tab-separated-values")) {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "Use path for binary artifacts; content accepts UTF-8 text families.")
			}
			if req.Action == "create" {
				req.Title = titleFrom(req.Title, firstNonEmpty(req.Filename, sourceName))
			}
			hintName := req.Filename
			if hintName == "" {
				hintName = sourceName
			}
			filename := ""
			if req.Action == "create" || hintName != "" {
				filename = displayFilename(req.Title, hintName, d)
			}
			if filename != "" && filepath.Ext(strings.ToLower(filename)) != d.extension && d.extension != "" {
				filename = strings.TrimSuffix(filename, filepath.Ext(filename)) + d.extension
				overridden = true
			}
			language := d.language
			if req.Language != "" && d.family == "code" {
				language = req.Language
			}
			if req.Family != "" && req.Family != d.family {
				overridden = true
			}
			if req.Kind != "" && req.Kind != d.family {
				overridden = true
			}
			var doc Document
			if req.Action == "create" {
				id := make([]byte, 16)
				if _, err = rand.Read(id); err != nil {
					return tools.ToolResult{}, typedCause("ERR-ARTIFACT-ID", "Could not allocate an artifact identity.", err)
				}
				req.ID = hex.EncodeToString(id)
				doc, err = store.CreateBytes(ctx, req.ID, req.Title, d.family, d.mediaType, filename, language, data, conversation, author, operation)
			} else {
				doc, err = store.UpdateBytes(ctx, req.ID, req.Title, d.family, d.mediaType, filename, language, data, conversation, author, operation)
			}
			if err != nil {
				return tools.ToolResult{}, storeFailure(ctx, err, req.ID, operation)
			}
			event := "artifact.created"
			if req.Action == "update" {
				event = "artifact.updated"
			}
			warnedStoreFailure.Store(false)
			slog.InfoContext(ctx, event, "module", "artifact", "receipt", true, "id", req.ID, "version", doc.Version.Version, "family", d.family, "media_type", d.mediaType, "size", doc.Size, "digest", doc.Digest, "source", source, "hint_overridden", overridden, "conversation", conversation, "operation_id", operation)
			return jsonResult(receipt(req.ID, doc.Version.Version, doc.Version))
		case "get":
			doc, err := store.Get(ctx, req.ID, req.Version)
			if err != nil {
				return tools.ToolResult{}, storeFailure(ctx, err, req.ID, operation)
			}
			warnedStoreFailure.Store(false)
			rec := receipt(req.ID, doc.Version.Version, doc.Version)
			if req.IncludeContent {
				if !textFamily(rec.Family) {
					return tools.ToolResult{}, typed("ERR-ARTIFACT-BINARY-CONTENT", "Binary artifact content is not returned; keep or reread the source file.")
				}
				if len(doc.Content) > MaxContent {
					return tools.ToolResult{}, typed("ERR-ARTIFACT-OVERSIZE", "Text artifact content exceeds 1 MiB.")
				}
				return jsonResult(struct {
					Receipt Receipt `json:"receipt"`
					Content string  `json:"content"`
				}{rec, doc.Content})
			}
			return jsonResult(rec)
		case "list":
			if req.Offset < 0 || req.Limit < 0 || req.Limit > 100 {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "List offset must be nonnegative and limit must be 0–100.")
			}
			limit := req.Limit
			if limit == 0 {
				limit = 20
			}
			items, total, err := store.List(conversation, req.Offset, limit)
			if err != nil {
				return tools.ToolResult{}, storeFailure(ctx, err, "", operation)
			}
			warnedStoreFailure.Store(false)
			next := req.Offset + len(items)
			if next >= total {
				next = 0
			}
			return jsonResult(struct {
				Artifacts  []Receipt `json:"artifacts"`
				Offset     int       `json:"offset"`
				Limit      int       `json:"limit"`
				Total      int       `json:"total"`
				NextOffset int       `json:"next_offset"`
			}{items, req.Offset, limit, total, next})
		default:
			return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "Action must be create, update, get, or list.")
		}
	}
}
func readSource(ctx context.Context, req request) ([]byte, string, string, error) {
	if req.Content != nil {
		return []byte(*req.Content), "content", "", nil
	}
	path, err := fsactions.ResolvePath(ctx, req.Path)
	if err != nil {
		return nil, "", "", typedCause("ERR-ARTIFACT-PATH", "The source path is not permitted.", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, "", "", typedCause("ERR-ARTIFACT-PATH", "The source file could not be accessed.", err)
	}
	if !info.Mode().IsRegular() {
		return nil, "", "", typed("ERR-ARTIFACT-PATH", "The source path must be a regular file.")
	}
	if info.Size() > MaxFile {
		return nil, "", "", typed("ERR-ARTIFACT-OVERSIZE", "File exceeds 128 MiB.")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, "", "", typedCause("ERR-ARTIFACT-PATH", "The source file could not be read.", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxFile+1))
	if err != nil {
		return nil, "", "", typedCause("ERR-ARTIFACT-PATH", "The source file could not be read.", err)
	}
	if int64(len(data)) > MaxFile {
		return nil, "", "", typed("ERR-ARTIFACT-OVERSIZE", "File exceeds 128 MiB.")
	}
	return data, "path", filepath.Base(path), nil
}
func titleFrom(title, hint string) string {
	if title != "" {
		return title
	}
	base := filepath.Base(hint)
	if base == "." || base == "" {
		return "Artifact"
	}
	base = strings.TrimSuffix(base, filepath.Ext(base))
	if base == "" {
		return "Artifact"
	}
	return base
}
func displayFilename(title, hint string, d detected) string {
	if hint == "" {
		return title + extensionFor(d)
	}
	base := filepath.Base(hint)
	if base == "." || base == string(filepath.Separator) || base == "" {
		base = title
	}
	if filepath.Ext(base) == "" {
		base += extensionFor(d)
	} else if d.extension != "" && filepath.Ext(strings.ToLower(base)) != d.extension {
		base = strings.TrimSuffix(base, filepath.Ext(base)) + d.extension
	}
	return base
}
func storeFailure(ctx context.Context, err error, id, operation string) error {
	if strings.HasPrefix(err.Error(), "ERR-ARTIFACT-OVERSIZE") {
		return typedCause("ERR-ARTIFACT-OVERSIZE", "Artifact exceeds its size limit.", err)
	}
	if strings.HasPrefix(err.Error(), "ERR-ARTIFACT-INVALID") {
		return typedCause("ERR-ARTIFACT-INVALID", err.Error(), err)
	}
	cause := causeName(err)
	if isActionableStoreFailure(err) && warnedStoreFailure.CompareAndSwap(false, true) {
		slog.WarnContext(ctx, "artifact store failure requires operator attention", "module", "artifact", "receipt", true, "id", id, "operation_id", operation, "cause", cause)
	}
	return typedCause("ERR-ARTIFACT-STORE", "Artifact store operation failed.", err)
}
func isActionableStoreFailure(err error) bool {
	var objectErr *objects.Error
	if errors.As(err, &objectErr) {
		return objectErr.Code == objects.CodeIO || objectErr.Code == objects.CodeCorrupt || objectErr.Code == objects.CodeMissing
	}
	return errors.Is(err, os.ErrPermission)
}
func causeName(err error) string {
	var objectErr *objects.Error
	if errors.As(err, &objectErr) {
		return "objects." + objectErr.Code
	}
	if errors.Is(err, os.ErrNotExist) {
		return "file_not_found"
	}
	if errors.Is(err, os.ErrPermission) {
		return "permission_denied"
	}
	return fmt.Sprintf("%T", err)
}
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
func jsonResult(value any) (tools.ToolResult, error) { return tools.JSONResult(value) }
func typed(code, msg string) error                   { return typedCause(code, msg, nil) }
func typedCause(code, msg string, cause error) error {
	underlying := seam.UnderlyingCause{Source: "internal/tools/artifact", Type: code}
	if cause != nil {
		underlying.Message = causeName(cause)
		underlying.CauseChain = []string{underlying.Message}
	}
	return seam.TypedError{Code: seam.Code(code), Phase: seam.PhaseValidation, Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: msg, UnderlyingCause: underlying}
}
