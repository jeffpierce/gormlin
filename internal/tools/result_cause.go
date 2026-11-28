package tools

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// resultFailure reads the failure out of an error result that carries no
// Failure: a rich handler that answered with IsError itself. It looks in the
// places tools put a typed answer (host termination metadata, exec's job
// fields, the {code, message, cause_type} refusal reply, an "ERR-X: " prefix)
// for a code and a closed-vocabulary type.
//
// The result's text is never the cause's detail: it is the model's view and
// can hold anything the far side sent (an MCP server's _meta, a page's text).
// Only exec's host-authored job fields give a detail. A handler's own Go
// error keeps its redacted text through failureFromError instead.
func resultFailure(toolName string, result ToolResult) *Failure {
	f := &Failure{Kind: FailureTool, Cause: seam.Cause{Source: "tool." + safeLabel(toolName), Type: "error_result"}}
	c := &f.Cause
	message := strings.TrimSpace(result.Content)
	detail := ""
	if result.Canonical != nil && len(result.Canonical.Metadata) > 0 {
		var metadata toolTerminationMetadata
		if json.Unmarshal(result.Canonical.Metadata, &metadata) == nil {
			if toolErrorCodePattern.MatchString(metadata.Termination.Code) {
				c.Code = seam.Code(metadata.Termination.Code)
			}
			if metadata.Termination.Outcome == "cancelled" {
				f.Kind, c.Type = FailureCancelled, "invocation_cancelled"
			}
		}
	}
	if toolName == "exec" {
		if fields, ok := execFailure(result); ok {
			if toolErrorCodePattern.MatchString(fields.ErrorCode) {
				c.Code = seam.Code(fields.ErrorCode)
			}
			switch {
			case fields.Error != "":
				detail, c.Type = fields.Error, "exec_error"
			case (fields.Outcome == "cancelled" || fields.Outcome == "interrupted") && labelPattern.MatchString(fields.ReasonCode):
				// A stopped or deadline-killed job's exit status is the kill's, not the cause.
				detail, c.Type = "job "+fields.Outcome+": "+fields.ReasonCode, "job_"+fields.Outcome
			case fields.ExitCode != nil && *fields.ExitCode != 0:
				detail, c.Type = fmt.Sprintf("command exited with status %d", *fields.ExitCode), "exit_nonzero"
			}
		}
	}
	if reply, ok := jsonErrorReply(result); ok && toolErrorCodePattern.MatchString(reply.Code) {
		c.Code = seam.Code(reply.Code)
		if labelPattern.MatchString(reply.CauseType) {
			c.Type = reply.CauseType
		}
	} else if split := strings.Index(message, ": "); split > 0 {
		if candidate := strings.TrimSpace(message[:split]); toolErrorCodePattern.MatchString(candidate) {
			c.Code = seam.Code(candidate)
		}
	}
	c.Detail = firstLine(detail)
	return f
}

var toolErrorCodePattern = regexp.MustCompile(`^ERR-[A-Z0-9-]{1,80}$`)

type toolTerminationMetadata struct {
	Termination struct {
		Code    string `json:"code"`
		Outcome string `json:"outcome"`
	} `json:"gormlin_tool_termination"`
}

type execFailureFields struct {
	ErrorCode  string `json:"error_code"`
	Error      string `json:"error"`
	Outcome    string `json:"outcome"`
	ReasonCode string `json:"reason_code"`
	ExitCode   *int   `json:"exit_code"`
}

type jsonErrorFields struct {
	Code      string `json:"code"`
	CauseType string `json:"cause_type"`
}

// jsonErrorReply reads the {code, message, cause_type} reply tools return for a refusal.
func jsonErrorReply(result ToolResult) (jsonErrorFields, bool) {
	for _, block := range result.Blocks {
		if block.Type != BlockTypeJSON || len(block.Data) == 0 {
			continue
		}
		var f jsonErrorFields
		if json.Unmarshal(block.Data, &f) == nil && f.Code != "" {
			return f, true
		}
	}
	return jsonErrorFields{}, false
}

func execFailure(result ToolResult) (execFailureFields, bool) {
	for _, block := range result.Blocks {
		if block.Type != BlockTypeJSON || len(block.Data) == 0 {
			continue
		}
		var fields execFailureFields
		if json.Unmarshal(block.Data, &fields) == nil {
			return fields, true
		}
	}
	return execFailureFields{}, false
}

// firstLine is the operator-summary-redacted first line of a host-authored
// error text. Only the first line: a multi-line body is output, not a cause.
func firstLine(value string) string {
	value = strings.TrimSpace(strings.SplitN(value, "\n", 2)[0])
	if utf8.RuneCountInString(value) > 512 {
		value = string([]rune(value)[:512])
	}
	value, _ = diag.RedactOperatorSummary(value)
	return value
}

var labelPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// safeLabel keeps a tool name usable as a cause source; a provider can send
// any string as a tool name.
func safeLabel(name string) string {
	if labelPattern.MatchString(name) {
		return name
	}
	return "unnamed"
}
