package message

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/tools"
)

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

// toolReceiptFailure keeps the receipt to a code and an operator-safe cause;
// it never records arbitrary tool output as an error body.
func toolReceiptFailure(toolName string, result tools.ToolResult) (string, string) {
	if !result.IsError {
		return "", "tool returned a result"
	}
	code, cause := "tool-error", "tool returned an untyped error"
	if result.Canonical != nil && len(result.Canonical.Metadata) > 0 {
		var metadata toolTerminationMetadata
		if json.Unmarshal(result.Canonical.Metadata, &metadata) == nil {
			if toolErrorCodePattern.MatchString(metadata.Termination.Code) {
				code = metadata.Termination.Code
			}
			if metadata.Termination.Outcome == "cancelled" {
				cause = "context canceled"
			}
		}
	}
	message := strings.TrimSpace(result.Content)
	if toolName == "exec" {
		if fields, ok := execFailure(result); ok {
			if toolErrorCodePattern.MatchString(fields.ErrorCode) {
				code = fields.ErrorCode
			}
			if fields.Error != "" {
				message = fields.Error
				cause = fields.Error
			} else if (fields.Outcome == "cancelled" || fields.Outcome == "interrupted") && fields.ReasonCode != "" {
				// A stopped or deadline-killed job's exit status is the kill's, not the cause.
				message = "job " + fields.Outcome + ": " + fields.ReasonCode
				cause = message
			} else if fields.ExitCode != nil && *fields.ExitCode != 0 {
				message = fmt.Sprintf("command exited with status %d", *fields.ExitCode)
				cause = message
			}
		}
	}
	if reply, ok := jsonErrorReply(result); ok && toolErrorCodePattern.MatchString(reply.Code) {
		code = reply.Code
		if reply.Message != "" {
			cause = reply.Message
		}
		message = ""
	}
	if split := strings.Index(message, ": "); split > 0 {
		candidate := strings.TrimSpace(message[:split])
		if toolErrorCodePattern.MatchString(candidate) {
			code, cause = candidate, message[split+2:]
		}
	}
	return code, safeToolErrorCause(cause)
}

type jsonErrorFields struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	CauseType string `json:"cause_type"`
}

// jsonErrorReply reads the {code, message, cause_type} reply tools return for a refusal.
func jsonErrorReply(result tools.ToolResult) (jsonErrorFields, bool) {
	for _, block := range result.Blocks {
		if block.Type != tools.BlockTypeJSON || len(block.Data) == 0 {
			continue
		}
		var f jsonErrorFields
		if json.Unmarshal(block.Data, &f) == nil && f.Code != "" {
			return f, true
		}
	}
	return jsonErrorFields{}, false
}

// toolRefusalCause is the typed refusal a failed tool reply carries, or "".
func toolRefusalCause(result tools.ToolResult) string {
	if reply, ok := jsonErrorReply(result); ok {
		return reply.CauseType
	}
	return ""
}

// appendRefusalCause adds cause_type to a failed tool's receipt attrs when the
// reply carries a typed refusal.
func appendRefusalCause(attrs []any, result tools.ToolResult) []any {
	if refusal := toolRefusalCause(result); refusal != "" {
		return append(attrs, "cause_type", refusal)
	}
	return attrs
}

func execFailure(result tools.ToolResult) (execFailureFields, bool) {
	for _, block := range result.Blocks {
		if block.Type != tools.BlockTypeJSON || len(block.Data) == 0 {
			continue
		}
		var fields execFailureFields
		if json.Unmarshal(block.Data, &fields) == nil {
			return fields, true
		}
	}
	return execFailureFields{}, false
}

func safeToolErrorCause(value string) string {
	value = strings.TrimSpace(strings.SplitN(value, "\n", 2)[0])
	if value == "" || utf8.RuneCountInString(value) > 512 {
		return "tool failed; detailed cause omitted"
	}
	value, _ = diag.RedactOperatorSummary(value)
	runes := []rune(value)
	if len(runes) > 180 {
		value = string(runes[:179]) + "…"
	}
	return value
}

// receiptAction is the only part of a call's summary that reaches the
// diagnostics log. Tool arguments stay out of diagnostics (the tool-loop
// receipt tests pin that), so the target is never logged here; the operator
// sees it on the tool row instead. The action is logged only for product tool
// families whose "action" is a schema enum, and only when it is a plain
// identifier.
func receiptAction(tool, action string) string {
	switch tool {
	case "fs", "exec", "browser", "palace", "mcp", "web_search", "introspect", "computer_use",
		"jobs", "dag", "agents", "notify", "skill", "teams", "roster", "spawn_agent", "palace_message":
	default:
		return ""
	}
	if !receiptActionPattern.MatchString(action) {
		return ""
	}
	return action
}

var receiptActionPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,39}$`)
