package skill

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type request struct {
	Action string `json:"action"`
	Name   string `json:"name,omitempty"`
}

type errorReply struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type listReply struct {
	CatalogDigest  string                 `json:"catalog_digest"`
	ConfigRevision string                 `json:"config_revision"`
	Skills         []skillMetadata        `json:"skills"`
	Diagnostics    []seam.SkillDiagnostic `json:"diagnostics,omitempty"`
}

type skillMetadata struct {
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	License       string            `json:"license,omitempty"`
	Compatibility string            `json:"compatibility,omitempty"`
	AllowedTools  string            `json:"allowed_tools,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty"`
	Path          string            `json:"path"`
	Directory     string            `json:"directory"`
	SHA256        string            `json:"sha256"`
}

type loadReply struct {
	Name           string `json:"name"`
	FullText       string `json:"full_text"`
	SourcePath     string `json:"source_path"`
	Directory      string `json:"directory"`
	SHA256         string `json:"sha256"`
	CatalogDigest  string `json:"catalog_digest"`
	ConfigRevision string `json:"config_revision"`
	ResourceHint   string `json:"resource_hint"`
}

func Handler() tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		var req request
		dec := json.NewDecoder(bytes.NewReader(call.Arguments))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			return failed("invalid_arguments", fmt.Sprintf("invalid skill arguments: %v", err)), nil
		}
		if dec.Decode(new(any)) != io.EOF {
			return failed("invalid_arguments", "skill arguments contain trailing data"), nil
		}
		execution := tools.ExecutionContextFrom(ctx)
		catalog := execution.Skills
		if catalog == nil {
			logRead(ctx, execution, "unavailable", "", "", "", 0)
			return failed("catalog_unavailable", "the captured skill catalog is unavailable"), nil
		}
		switch req.Action {
		case "list":
			metadata := make([]skillMetadata, 0, len(catalog.Skills))
			for _, entry := range catalog.Skills {
				metadata = append(metadata, skillMetadata{entry.Name, entry.Description, entry.License,
					entry.Compatibility, entry.AllowedTools, entry.Metadata, entry.Path, entry.Directory, entry.SHA256})
			}
			result, err := tools.JSONResult(listReply{catalog.Digest, execution.ConfigRevision.String(), metadata, catalog.Diagnostics})
			if err == nil {
				logRead(ctx, execution, "list", "", "", catalog.Digest, 0)
			}
			return result, err
		case "load":
			if req.Name == "" {
				return failed("invalid_arguments", "skill action=load requires a non-empty exact name"), nil
			}
			for _, entry := range catalog.Skills {
				if entry.Name != req.Name {
					continue
				}
				result, err := tools.JSONResult(loadReply{entry.Name, entry.FullText, entry.Path, entry.Directory,
					entry.SHA256, catalog.Digest, execution.ConfigRevision.String(), "Resolve referenced files relative to directory; resources are not included in this result."})
				if err == nil {
					logRead(ctx, execution, "load", entry.Name, entry.Path, catalog.Digest, len(entry.FullText))
				}
				return result, err
			}
			return failed("skill_not_found", fmt.Sprintf("no captured skill has exact name %q", req.Name)), nil
		default:
			return failed("invalid_action", "skill action must be list or load"), nil
		}
	}
}

func failed(code, message string) tools.ToolResult {
	result, err := tools.JSONResult(errorReply{code, message})
	if err != nil {
		result = tools.TextResult(message)
	}
	result.IsError = true
	return result
}

func logRead(ctx context.Context, execution tools.ExecutionContext, action, name, path, digest string, byteCount int) {
	slog.Default().InfoContext(ctx, "skill catalog read", "module", "tools", "family", "skill", "action", action,
		"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID,
		"config_revision", execution.ConfigRevision, "catalog_digest", digest,
		"skill_name", name, "source_path", path, "byte_count", byteCount)
}
