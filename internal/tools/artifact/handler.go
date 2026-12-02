package artifact

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/tools"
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
			data, source, sourceName, sourceFile, sourceSize, err := readSource(ctx, req)
			if err != nil {
				return tools.ToolResult{}, err
			}
			if sourceFile != nil {
				defer sourceFile.Close()
			}
			if source == "content" && len(data) == 0 {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "Artifact content is empty.")
			}
			if sourceSize > MaxFile {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-OVERSIZE", "File exceeds 128 MiB.")
			}
			if source == "content" && !utf8.Valid(data) {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "Text content must be valid UTF-8.")
			}
			if source == "content" && len(data) > MaxContent {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-OVERSIZE", "Text content exceeds 1 MiB.")
			}
			if req.Action == "update" && req.Kind == "" {
				req.Kind = store.LegacyKind(req.ID)
			}
			name := firstNonEmpty(req.Filename, sourceName)
			if req.Action == "update" && name == "" && req.Family == "" {
				// No new name and no new family: the stored name decides what the
				// bytes are, exactly as it did at create, so config.toml stays code.
				if prev, getErr := store.Get(ctx, req.ID, 0); getErr == nil {
					name = inheritedName(prev.Version.Filename, data)
				}
			}
			d, overridden := detected{}, false
			if source == "path" {
				d, overridden, err = sniffPath(sourceFile, sourceSize, name, req.Family, req.Kind, req.Language)
			} else {
				d, overridden = sniffContent(data, name, req.Family, req.Kind, req.Language)
			}
			if err != nil {
				return tools.ToolResult{}, typedCause("ERR-ARTIFACT-PATH", "The source file could not be inspected.", err)
			}
			if source == "content" && !textFamily(d.family) && !(d.family == "spreadsheet" && (d.mediaType == "text/csv" || d.mediaType == "text/tab-separated-values")) {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "Use path for binary artifacts; content accepts UTF-8 text families.")
			}
			if req.Action == "create" {
				if len([]rune(req.Title)) > 200 {
					return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "title must be at most 200 characters.")
				}
				req.Title = titleFrom(req.Title, firstNonEmpty(req.Filename, sourceName))
			} else if len([]rune(req.Title)) > 200 {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "title must be at most 200 characters.")
			}
			req.Title = cleanReceiptText(req.Title, 200)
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
			filename = cleanReceiptText(filename, 255)
			if len([]rune(filename)) > 255 {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "filename must be at most 255 characters.")
			}
			language := d.language
			if req.Language != "" && d.family == "code" {
				language = req.Language
			}
			if len([]rune(language)) > 64 {
				return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "language must be at most 64 characters.")
			}
			language = cleanReceiptText(language, 64)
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
				if source == "path" {
					doc, err = store.CreateFile(ctx, req.ID, req.Title, d.family, d.mediaType, filename, language, sourceFile, conversation, author, operation)
				} else {
					doc, err = store.CreateBytes(ctx, req.ID, req.Title, d.family, d.mediaType, filename, language, data, conversation, author, operation)
				}
			} else {
				if source == "path" {
					doc, err = store.UpdateFile(ctx, req.ID, req.Title, d.family, d.mediaType, filename, language, sourceFile, conversation, author, operation)
				} else {
					doc, err = store.UpdateBytes(ctx, req.ID, req.Title, d.family, d.mediaType, filename, language, data, conversation, author, operation)
				}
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
				if doc.Size > MaxContent {
					return tools.ToolResult{}, typed("ERR-ARTIFACT-OVERSIZE", "Text artifact content exceeds 1 MiB.")
				}
				content, readErr := store.ReadContent(ctx, doc)
				if readErr != nil {
					return tools.ToolResult{}, storeFailure(ctx, readErr, req.ID, operation)
				}
				if len(content) > MaxContent {
					return tools.ToolResult{}, typed("ERR-ARTIFACT-OVERSIZE", "Text artifact content exceeds 1 MiB.")
				}
				return jsonResult(struct {
					Receipt Receipt `json:"receipt"`
					Content string  `json:"content"`
				}{rec, content})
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
