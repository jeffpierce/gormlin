package appserver

import (
	"encoding/json"
	"errors"
	"strings"
)

// turnStartRejectionDetail classifies a turn/start JSON-RPC rejection into
// closed, text-free markers carried on CapturedAuthError.CauseChain. Codex's
// structured codexErrorInfo wins; otherwise a few fixed phrases are matched in
// memory. The RPC message itself is never logged or returned.
func turnStartRejectionDetail(err error) []string {
	var rpc rpcError
	if !errors.As(err, &rpc) {
		return nil
	}
	out := []string{}
	var data struct {
		CodexErrorInfo json.RawMessage `json:"codexErrorInfo"`
	}
	if len(rpc.Data) > 0 && json.Unmarshal(rpc.Data, &data) == nil {
		if name := codexErrorInfoName(data.CodexErrorInfo); name != "" {
			out = append(out, "codex_error_info:"+name)
		}
	}
	if len(rpc.Message) > 64*1024 {
		return append(out, "rejection:unclassified")
	}
	message := strings.ToLower(rpc.Message)
	class := "unclassified"
	switch {
	case strings.Contains(message, "maximum length") || strings.Contains(message, "too long") || strings.Contains(message, "too large"):
		class = "input_too_large"
	case strings.Contains(message, "model") && (strings.Contains(message, "not supported") || strings.Contains(message, "unknown") || strings.Contains(message, "not found") || strings.Contains(message, "unavailable")):
		class = "model_unavailable"
	case strings.Contains(message, "effort"):
		class = "effort_invalid"
	case strings.Contains(message, "image"):
		class = "image_rejected"
	case strings.Contains(message, "auth") || strings.Contains(message, "log in") || strings.Contains(message, "login"):
		class = "not_authenticated"
	case strings.Contains(message, "active turn") || strings.Contains(message, "in progress"):
		class = "turn_already_active"
	}
	return append(out, "rejection:"+class)
}

func codexErrorInfoName(raw json.RawMessage) string {
	var name string
	if json.Unmarshal(raw, &name) == nil {
		return boundedIdentifier(name)
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) == nil && len(object) == 1 {
		for key := range object {
			return boundedIdentifier(key)
		}
	}
	return ""
}

func boundedIdentifier(s string) string {
	if len(s) == 0 || len(s) > 64 {
		return ""
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return ""
		}
	}
	return s
}
