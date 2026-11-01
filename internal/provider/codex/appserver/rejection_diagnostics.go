package appserver

import (
	"errors"
	"log/slog"
	"strings"
)

// These phrases are fixed validation templates present in the installed
// codex-cli 0.155.0-alpha.9 binary. Classify in memory; never log RPC message,
// data, request params, tool descriptions, or provider-supplied names.
func logRequestRejection(pid int, method string, err error) {
	if method != MethodThreadStart && method != MethodThreadResume && method != MethodThreadCompactStart {
		return
	}
	var rpc rpcError
	if !errors.As(err, &rpc) {
		return
	}
	reason := "rpc_request_rejected"
	if method == MethodThreadStart {
		reason = "thread_start_rejected"
		if len(rpc.Message) <= 64*1024 {
			reason = threadStartRejectionReason(strings.ToLower(rpc.Message))
		}
	} else if method == MethodThreadResume {
		reason = "thread_resume_rejected"
	} else if method == MethodThreadCompactStart {
		reason = "context_compaction_rejected"
	}
	slog.Warn("codex request rejection detail", "module", "provider.codex.protocol", "receipt", true,
		"pid", pid, "method", method, "provider_status", rpcStatus(rpc.Code),
		"rpc_code", rpc.Code, "rejection_reason", reason, "message_bytes", len(rpc.Message), "data_present", len(rpc.Data) > 0)
}

func threadStartRejectionReason(message string) string {
	for _, match := range []struct{ phrase, cause string }{
		{"dynamic tools must use either canonical or legacy format consistently", "dynamic_tools_format_mixed"},
		{"dynamic tool namespace must not be empty", "dynamic_namespace_empty"},
		{"duplicate dynamic tool namespace", "dynamic_namespace_duplicate"},
		{"dynamic tool namespace must contain at least one tool", "dynamic_namespace_tools_empty"},
		{"dynamic tool namespace collides with a reserved responses api namespace", "dynamic_namespace_collision"},
		{"dynamic tool namespace is reserved", "dynamic_namespace_reserved"},
		{"dynamic tool namespace description must be at most", "dynamic_namespace_description_limit"},
		{"dynamic tool namespace has leading/trailing whitespace", "dynamic_namespace_whitespace"},
		{"dynamic tool name must not be empty", "dynamic_name_empty"},
		{"duplicate dynamic tool name", "dynamic_name_duplicate"},
		{"dynamic tool input schema is not supported", "dynamic_schema_unsupported"},
		{"deferred dynamic tool must include a namespace", "dynamic_deferred_namespace_missing"},
		{"dynamic tool name is reserved", "dynamic_name_reserved"},
		{"dynamic tool name has leading/trailing whitespace", "dynamic_name_whitespace"},
		{"requires experimentalapi capability", "experimental_api_required"},
		{"invalid request: unknown variant", "request_variant_unknown"},
	} {
		if strings.Contains(message, match.phrase) {
			return match.cause
		}
	}
	return "unclassified"
}
