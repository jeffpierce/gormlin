// Package palacememory exposes the bounded Palace memory CRUD/find tool.
package palacememory

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_memory"

const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["query","get","save","delete","databases"]},"database":{"type":"string"},"text":{"type":"string"},"archive":{"type":"string","enum":["active","archived","all"]},"offset":{"type":"integer"},"limit":{"type":"integer"},"memory_id":{"type":"integer","minimum":0},"offset_bytes":{"type":"integer","minimum":0},"max_bytes":{"type":"integer","minimum":1,"maximum":65536},"memory":{"type":"object","additionalProperties":false,"properties":{"memory_id":{"type":"integer","minimum":0},"memory_type":{"type":"string"},"subject":{"type":"string"},"content":{"type":"string"},"keywords":{"type":"array","items":{"type":"string"}},"tags":{"type":"array","items":{"type":"string"}},"foundational":{"type":"boolean"},"archived":{"type":"boolean"}}}}}`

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

type Config struct{ Service seam.PalaceMemoryService }

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        FamilyName,
		Description: "Find and manage Palace memories. Actions: databases lists the databases and which one this call uses by default (it takes no database argument); query searches a database with the top-level text field (archive selects active, archived, or all); get reads one memory by memory_id; save writes one; delete removes one by memory_id. An explicit database wins; omitting it uses the captured personal database, then the configured global default. Saving a new memory to a database name that does not exist creates that database (1-64 letters, digits, _ or -, starting with a letter or digit). Save with no memory_id creates a memory and returns its memory_id; save with a memory_id changes that memory, and subject, memory_type, content, keywords, tags and foundational you leave out stay as they are (archived is always applied, so send the value you want). To clear keywords or tags send an empty list; to unset foundational send false. Content is required only when creating; an explicitly empty content is refused. Content may be up to 8 MiB. Get returns up to max_bytes (default 65536) of content from offset_bytes, with the total size and the next offset.",
		InputSchema: []byte(schema),
	}
}

func Register(registry *tools.Registry, service seam.PalaceMemoryService) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(service))
	}
}

func Handler(service seam.PalaceMemoryService) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if service == nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeRouteUnavailable, Message: "Palace memory authority is unavailable"}
		}
		p, err := decode(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if p.Action != "databases" {
			p.Database = tools.ResolvePalaceDatabase(ctx, p.Database)
		}
		if p.Action != "databases" && p.Database == "" {
			return tools.ToolResult{}, invalid("database is required when neither a captured personal database nor a configured global default is available")
		}
		if err := ctx.Err(); err != nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeCancelled, Message: "Palace memory operation was cancelled", Cause: err}
		}
		if err := authorize(ctx, p); err != nil {
			return tools.ToolResult{}, err
		}
		slog.DebugContext(ctx, "Palace memory tool dispatch", "module", "tools", "family", FamilyName, "action", p.Action, "database", p.Database)
		switch p.Action {
		case "databases":
			return listDatabases(ctx, service)
		case "query":
			page, callErr := service.QueryMemories(ctx, p.Query())
			if callErr != nil {
				return tools.ToolResult{}, serviceErrorFor(ctx, service, callErr)
			}
			return boundedJSON(queryResult{Database: page.Database, Memories: page.Memories, Total: page.Total, Offset: page.Offset, Limit: page.Limit})
		case "get":
			memory, callErr := service.ReadMemory(ctx, p.Database, *p.MemoryID)
			if callErr != nil {
				return tools.ToolResult{}, serviceErrorFor(ctx, service, callErr)
			}
			if p.ExpectedUpdated != "" && memory.UpdatedAt != p.ExpectedUpdated {
				return tools.ToolResult{}, &Error{Code: seam.CodeGenerationStale, Message: "Palace memory changed; reload before reading another range."}
			}
			offset, max := p.Range()
			memory, contentRange, err := rangeMemory(memory, offset, max)
			if err != nil {
				return tools.ToolResult{}, err
			}
			return boundedJSON(getResult{Database: p.Database, Memory: memory, ContentRange: contentRange})
		case "save", "delete":
			receipt, callErr := service.MutateMemory(ctx, p.Mutation())
			if callErr != nil {
				return tools.ToolResult{}, serviceErrorFor(ctx, service, callErr)
			}
			return boundedJSON(mutationResult{Database: receipt.Database, MemoryID: receipt.Memory.ID})
		default:
			return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified, Message: "unknown Palace memory action"}
		}
	}
}

type queryResult struct {
	Database string                     `json:"database"`
	Memories []seam.PalaceMemorySummary `json:"memories"`
	Total    int                        `json:"total"`
	Offset   int                        `json:"offset"`
	Limit    int                        `json:"limit"`
}

type getResult struct {
	Database     string            `json:"database"`
	Memory       seam.PalaceMemory `json:"memory"`
	ContentRange contentRange      `json:"content_range"`
}

// mutationResult is all a save or delete tells the caller: where it landed
// and which memory it is.
type mutationResult struct {
	Database string `json:"database"`
	MemoryID int64  `json:"memory_id"`
}

type contentRange struct {
	OffsetBytes     int  `json:"offset_bytes"`
	ReturnedBytes   int  `json:"returned_bytes"`
	TotalBytes      int  `json:"total_bytes"`
	NextOffsetBytes int  `json:"next_offset_bytes"`
	Complete        bool `json:"complete"`
	EOF             bool `json:"eof"`
}

func rangeMemory(memory seam.PalaceMemory, offset, max int) (seam.PalaceMemory, contentRange, error) {
	content := []byte(memory.Content)
	if !utf8.Valid(content) {
		return seam.PalaceMemory{}, contentRange{}, invalid("memory content is not valid UTF-8")
	}
	if offset < 0 || offset > len(content) {
		return seam.PalaceMemory{}, contentRange{}, invalid("offset_bytes is outside the content or not a UTF-8 boundary")
	}
	if offset < len(content) && offset > 0 && !utf8.RuneStart(content[offset]) {
		return seam.PalaceMemory{}, contentRange{}, invalid("offset_bytes is not a UTF-8 boundary")
	}
	end := offset + max
	if end > len(content) {
		end = len(content)
	}
	rawEnd := end
	for end > offset && end < len(content) && !utf8.RuneStart(content[end]) {
		end--
	}
	if rawEnd > offset && end == offset {
		return seam.PalaceMemory{}, contentRange{}, invalid("max_bytes is smaller than the next UTF-8 rune")
	}
	memory.Content = string(content[offset:end])
	return memory, contentRange{OffsetBytes: offset, ReturnedBytes: end - offset, TotalBytes: len(content), NextOffsetBytes: end,
		Complete: offset == 0 && end == len(content), EOF: end == len(content)}, nil
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified, Message: "Palace memory result could not be encoded", Cause: err}
	}
	if len(raw) > 768<<10 {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified, Message: "Palace memory result exceeds the 768 KiB tool bound"}
	}
	return tools.JSONResult(value)
}

func serviceError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: seam.CodeCancelled, Message: "Palace memory operation was cancelled", Cause: err}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		message := typed.Message
		if message == "" {
			message = "Palace memory operation failed"
		}
		return &Error{Code: typed.Code, Message: message, Cause: err}
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil && typedPtr.Code != "" {
		message := typedPtr.Message
		if message == "" {
			message = "Palace memory operation failed"
		}
		return &Error{Code: typedPtr.Code, Message: message, Cause: err}
	}
	return &Error{Code: seam.CodeRouteUnavailable, Message: "Palace memory operation failed", Cause: err}
}
