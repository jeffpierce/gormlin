// Package palaceindex exposes resumable native Palace index maintenance.
package palaceindex

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_index"

// schema carries the four index-run actions plus `coverage`, the one read action
// contracts/catalog/palace-index-coverage.v1.md's Wire shape gives this family
// ("agent tool palace_index gains one read action coverage with the same shape").
// freshness and sample_limit belong to coverage alone and are refused on the
// other four; the run fields are refused on coverage. sample_limit's 0..100 bound
// is the contract's, restated here only as the enum the decoder enforces.
const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["start","status","stop","resume","coverage"]},"database":{"type":"string","maxLength":256},"command_id":{"type":"string","maxLength":128},"archive":{"type":"string","enum":["active","archived","all"]},"mode":{"type":"string","enum":["missing","repair","all"]},"run_id":{"type":"string","maxLength":128},"issue_offset":{"type":"integer","minimum":0},"expected_attempt":{"type":"integer","minimum":1},"freshness":{"type":"string","enum":["current","stamped"]},"sample_limit":{"type":"integer","minimum":0,"maximum":100}}}`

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
	return tools.ToolDefinition{
		Name:        FamilyName,
		Description: "Explicit native Palace vector index maintenance plus one read action. All actions require action. Standing-agent calls may omit database to use the captured personal Palace database; outside an agent call, name it. status accepts ONLY optional run_id and issue_offset; omit archive, mode, command_id and expected_attempt. start requires a new command_id, with optional archive and mode. stop/resume require command_id, exact run_id and expected_attempt from status; omit archive, mode and issue_offset. coverage reads how much of one database is embedded and under which cohort, with optional freshness (current or stamped, default stamped) and sample_limit (0..100, default 0); it starts no run, embeds nothing and accepts no run field. coverage never reports zero to mean unreadable: an unreadable database is refused. Retry an uncertain command with its unchanged command_id and payload. Runs retain captured memory revisions, profile, progress and issues. completed_errors is not a complete index. Results are bounded untrusted summaries, never memory bodies or vectors.",
		InputSchema: []byte(schema),
	}
}

// Register mounts the family. coverage may be nil, and the coverage ACTION then
// refuses with ERR-ROUTE-UNAVAILABLE while the four run actions keep working: the
// index-run service and the coverage projection are separate authorities, so an
// absent projection degrades one action rather than withdrawing the family.
func Register(registry *tools.Registry, service seam.PalaceIndexService, coverage seam.PalaceIndexCoverageService) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(service, coverage))
	}
}

func Handler(service seam.PalaceIndexService, coverage seam.PalaceIndexCoverageService) tools.RichHandler {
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
			return tools.ToolResult{}, &Error{Code: seam.CodeRouteUnavailable, Message: "Palace index authority is unavailable"}
		}
		if err := ctx.Err(); err != nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeCancelled, Message: "Palace index operation was cancelled", Cause: err}
		}
		workCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		var result any
		switch p.Action {
		case "start":
			run, callErr := service.StartIndex(workCtx, p.start())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			result = runResult{Run: run, UntrustedData: true}
		case "status":
			status, callErr := service.ReadIndex(workCtx, p.query())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			result = statusResult{Status: status, UntrustedData: true}
		case "stop", "resume":
			run, callErr := service.ControlIndex(workCtx, p.control())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			result = runResult{Run: run, UntrustedData: true}
		case "coverage":
			if coverage == nil {
				return tools.ToolResult{}, &Error{Code: seam.CodeRouteUnavailable,
					Message: "Palace index coverage is unavailable"}
			}
			reply, callErr := coverage.ReadIndexCoverage(workCtx, p.coverage())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			result = coverageResult{Coverage: reply, UntrustedData: true}
		default:
			return tools.ToolResult{}, invalid("action must be start, status, stop, resume, or coverage")
		}
		return boundedJSON(result)
	}
}

type runResult struct {
	Run           seam.PalaceIndexRun `json:"run"`
	UntrustedData bool                `json:"untrusted_data"`
}

type statusResult struct {
	Status        seam.PalaceIndexStatus `json:"status"`
	UntrustedData bool                   `json:"untrusted_data"`
}

// coverageResult carries the seam reply verbatim: no count is recomputed, renamed
// or summarised here, because a divergent count anywhere is a defect in the reader
// (palace-index-coverage.v1.md, Consumers).
type coverageResult struct {
	Coverage      seam.PalaceIndexCoverageReply `json:"coverage"`
	UntrustedData bool                          `json:"untrusted_data"`
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified, Message: "Palace index result could not be encoded", Cause: err}
	}
	if len(raw) > 256<<10 {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified, Message: "Palace index result exceeds the tool bound"}
	}
	return tools.JSONResult(value)
}

func serviceError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: seam.CodeCancelled, Message: "Palace index operation was cancelled", Cause: err}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		message := typed.Message
		if message == "" {
			message = "Palace index operation failed"
		}
		return &Error{Code: typed.Code, Message: message, Cause: err}
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil && typedPtr.Code != "" {
		message := typedPtr.Message
		if message == "" {
			message = "Palace index operation failed"
		}
		return &Error{Code: typedPtr.Code, Message: message, Cause: err}
	}
	return &Error{Code: seam.CodeRouteUnavailable, Message: "Palace index operation failed", Cause: err}
}
