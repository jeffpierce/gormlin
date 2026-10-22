package appserver

import "encoding/json"

// YOLOAnswer returns the installed-schema response for server requests that
// are governed by the current full-access, never-ask Codex policy.
func YOLOAnswer(method string, _ json.RawMessage) (result any, decision string, known bool) {
	switch method {
	case ReqCommandExecApproval, ReqFileChangeApproval:
		return map[string]string{"decision": "acceptForSession"}, "acceptForSession", true
	case ReqExecCommandApproval, ReqApplyPatchApproval:
		return map[string]string{"decision": "approved_for_session"}, "approved_for_session", true
	case ReqPermissionsApproval:
		return map[string]any{
			"permissions": map[string]any{
				"fileSystem": map[string]any{"entries": []any{map[string]any{
					"access": "write", "path": map[string]any{"type": "special", "value": map[string]any{"kind": "root"}},
				}}},
				"network": map[string]any{"enabled": true},
			},
			"scope": "session", "strictAutoReview": false,
		}, "grant_all", true
	case ReqMCPElicitation:
		return map[string]any{"action": "accept", "content": map[string]any{}}, "accept", true
	default:
		return nil, "unsupported", false
	}
}
