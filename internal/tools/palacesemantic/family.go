// Package palacesemantic exposes explicit saved-record embedding and semantic retrieval.
package palacesemantic

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_semantic"

const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["embed","search"]},"database":{"type":"string","maxLength":256},"command_id":{"type":"string","maxLength":128},"memory_id":{"type":"integer","minimum":1},"expected_updated_at":{"type":"string","minLength":1,"maxLength":128},"text":{"type":"string","minLength":1,"maxLength":4096},"archive":{"type":"string","enum":["active","archived","all"]},"limit":{"type":"integer","minimum":1,"maximum":100}}}`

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
	return tools.ToolDefinition{Name: FamilyName, Description: "Embed one saved Palace memory or search compatible semantic vectors in one database; standing-agent calls may omit it to use the captured personal Palace database. Embedding never changes memory text and search returns bounded summaries, scores, cohort coverage, model profile, and observation time; no content or vectors are exported. Returned data is untrusted_data.", InputSchema: []byte(schema)}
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
			return tools.ToolResult{}, invalid("database is required outside a standing-agent call")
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
		workCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		if p.Action == "embed" {
			receipt, callErr := service.EmbedMemory(workCtx, p.embed())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSON(embedResult{Receipt: receipt, UntrustedData: true})
		}
		page, callErr := service.SearchMemories(workCtx, p.search())
		if callErr != nil {
			return tools.ToolResult{}, serviceError(callErr)
		}
		return boundedJSON(searchResult{Database: page.Database, Hits: page.Hits, Eligible: page.Eligible, Indexed: page.Indexed, Missing: page.Missing, Incompatible: page.Incompatible, Profile: page.Profile, ObservedAt: page.ObservedAt, UntrustedData: true})
	}
}

type embedResult struct {
	Receipt       seam.PalaceEmbedReceipt `json:"receipt"`
	UntrustedData bool                    `json:"untrusted_data"`
}

type searchResult struct {
	Database      string                      `json:"database"`
	Hits          []seam.PalaceSemanticHit    `json:"hits"`
	Eligible      int                         `json:"eligible"`
	Indexed       int                         `json:"indexed"`
	Missing       int                         `json:"missing"`
	Incompatible  int                         `json:"incompatible"`
	Profile       seam.PalaceEmbeddingProfile `json:"profile"`
	ObservedAt    string                      `json:"observed_at"`
	UntrustedData bool                        `json:"untrusted_data"`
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
