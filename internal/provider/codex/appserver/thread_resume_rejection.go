package appserver

import (
	"encoding/json"
	"errors"
	"strings"
)

// threadResumeRejectionDetail classifies a thread/resume JSON-RPC rejection
// into closed, text-free markers carried on CapturedAuthError.CauseChain.
// Codex's structured codexErrorInfo wins; otherwise the fixed thread/resume
// error templates present in the installed Codex app-server binary are matched
// in memory. The RPC message itself is never logged or returned.
func threadResumeRejectionDetail(err error) []string {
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
	case strings.Contains(message, "no rollout found") || strings.Contains(message, "rollout path missing"):
		class = "thread_not_found"
	case strings.Contains(message, "open elsewhere"):
		class = "thread_open_elsewhere"
	case strings.Contains(message, "cannot resume running thread") || strings.Contains(message, "is closing"):
		class = "thread_running"
	case strings.Contains(message, "cannot resume paginated thread"):
		class = "paginated_resume_refused"
	case strings.Contains(message, "cannot resume"):
		class = "resume_refused"
	}
	return append(out, "rejection:"+class)
}

// ResumeRejection reports Codex's own answer when it refused thread/resume:
// its JSON-RPC status ("rpc:<code>") and closed, text-free markers. ok is
// false when the error is not an answer from Codex (a lost reply, a closed
// process, a cancelled request).
func ResumeRejection(err error) (status string, markers []string, ok bool) {
	var captured *CapturedAuthError
	if errors.As(err, &captured) && captured != nil && captured.Code != 0 {
		return rpcStatus(captured.Code), append([]string(nil), captured.CauseChain...), true
	}
	var rpc rpcError
	if errors.As(err, &rpc) {
		return rpcStatus(rpc.Code), threadResumeRejectionDetail(err), true
	}
	return "", nil, false
}
