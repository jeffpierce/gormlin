// Package palacesemantic exposes explicit saved-record embedding and semantic retrieval.
package palacesemantic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_semantic"

const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["embed","search"]},"database":{"type":"string","maxLength":256},"command_id":{"type":"string","maxLength":128},"memory_id":{"type":"integer","minimum":1},"text":{"type":"string","minLength":1,"maxLength":4096},"archive":{"type":"string","enum":["active","archived","all"]},"limit":{"type":"integer","minimum":1,"maximum":100}}}`

type Error struct {
	Code    seam.Code
	Message string
	Cause   error
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: FamilyName, Description: "Embed one memory, or search one database by meaning. Omit database to use your personal database, then the global default. " +
		"embed takes memory_id and an optional command_id (generated if omitted). It embeds the memory as saved now; if it is saved again meanwhile, the newest version is embedded instead (skip_cause memory_still_changing only if it keeps changing, and then its automatic embedding covers it). " +
		"search takes text (up to 4096 bytes), optional archive (default active) and limit (1-100, default 20) and returns memory summaries with similarity scores.", InputSchema: []byte(schema)}
}

func Register(registry *tools.Registry, service seam.PalaceSemanticService) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(service))
	}
}

func Handler(service seam.PalaceSemanticService) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		p, err := decode(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, err
		}
		p.Database = tools.ResolvePalaceDatabase(ctx, p.Database)
		if p.Database == "" {
			return tools.ToolResult{}, invalid("database is required when neither a captured personal database nor a configured global default is available")
		}
		if err := authorize(ctx, p); err != nil {
			return tools.ToolResult{}, err
		}
		if service == nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeRouteUnavailable, Message: "Palace semantic authority is unavailable"}
		}
		if err := ctx.Err(); err != nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeCancelled, Message: "Palace semantic operation was cancelled", Cause: err}
		}
		workCtx := ctx // no time limit: the call runs until it finishes or is stopped
		if p.Action == "embed" {
			receipt, callErr := service.EmbedMemory(workCtx, p.embed())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			slog.InfoContext(workCtx, "palace semantic embed completed", "module", FamilyName, "receipt", true,
				"operation_id", tools.ExecutionContextFrom(workCtx).OperationID, "command_id", receipt.CommandID,
				"database", receipt.Database, "memory_id", receipt.MemoryID, "source_updated_at", receipt.SourceUpdatedAt,
				"input_sha256", receipt.InputSHA256, "input_bytes", receipt.InputBytes,
				"config_revision", receipt.Profile.ConfigRevision, "model_digest", receipt.Profile.ModelDigest,
				"saved_at", receipt.SavedAt, "skip_cause", receipt.SkipCause)
			return boundedJSON(embedResult{Database: receipt.Database, MemoryID: receipt.MemoryID,
				Embedded: receipt.SkipCause == "", SkipCause: receipt.SkipCause})
		}
		page, callErr := service.SearchMemories(workCtx, p.search())
		if callErr != nil {
			return tools.ToolResult{}, serviceError(callErr)
		}
		slog.InfoContext(workCtx, "palace semantic search observed", "module", FamilyName,
			"operation_id", tools.ExecutionContextFrom(workCtx).OperationID, "database", page.Database,
			"observed_at", page.ObservedAt, "config_revision", page.Profile.ConfigRevision,
			"model_digest", page.Profile.ModelDigest, "eligible", page.Eligible, "indexed", page.Indexed,
			"missing", page.Missing, "incompatible", page.Incompatible, "hit_count", len(page.Hits))
		return boundedJSON(searchResult{Database: page.Database, Hits: page.Hits, Eligible: page.Eligible, Indexed: page.Indexed, Missing: page.Missing, Incompatible: page.Incompatible, Profile: page.Profile, ObservedAt: page.ObservedAt})
	}
}

type embedResult struct {
	Database  string `json:"database"`
	MemoryID  int64  `json:"memory_id"`
	Embedded  bool   `json:"embedded"`
	SkipCause string `json:"skip_cause,omitempty"`
}

type searchResult struct {
	Database     string                      `json:"database"`
	Hits         []seam.PalaceSemanticHit    `json:"hits"`
	Eligible     int                         `json:"eligible"`
	Indexed      int                         `json:"indexed"`
	Missing      int                         `json:"missing"`
	Incompatible int                         `json:"incompatible"`
	Profile      seam.PalaceEmbeddingProfile `json:"profile"`
	ObservedAt   string                      `json:"-"`
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified, Message: "Palace semantic result could not be encoded", Cause: err}
	}
	if len(raw) > 256<<10 {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified, Message: "Palace semantic result exceeds the tool bound"}
	}
	return tools.JSONResult(value)
}

func serviceError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: seam.CodeCancelled, Message: "Palace semantic operation was cancelled", Cause: err}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		message := typed.Message
		if message == "" {
			message = "Palace semantic operation failed"
		}
		return &Error{Code: typed.Code, Message: message, Cause: err}
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil && typedPtr.Code != "" {
		message := typedPtr.Message
		if message == "" {
			message = "Palace semantic operation failed"
		}
		return &Error{Code: typedPtr.Code, Message: message, Cause: err}
	}
	return &Error{Code: seam.CodeRouteUnavailable, Message: "Palace semantic operation failed", Cause: err}
}
