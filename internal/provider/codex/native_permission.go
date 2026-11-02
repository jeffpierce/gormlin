package codex

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// consultPermission asks the toolperm authority (through the dispatch host
// control) about a command or patch approval. Other methods and a dispatch
// with no authority are not refused; refused carries the cause and declines
// the approval whatever the tier says.
func consultPermission(ctx context.Context, req seam.DispatchRequest, msg InboundMessage) (refused bool, cause string) {
	host := req.HostTools
	if host == nil || host.NativeApproval == nil {
		return false, ""
	}
	var p struct {
		approvalParams
		Command json.RawMessage `json:"command"`
	}
	if err := json.Unmarshal(msg.Params, &p); err != nil {
		return true, "approval request shape unreadable: " + err.Error()
	}
	r := seam.NativeApprovalRequest{CallID: string(seam.NewOpaqueID())}
	switch msg.Method {
	case appserver.ReqCommandExecApproval, appserver.ReqExecCommandApproval:
		r.Subject, r.Paths = "exec.run", []string{p.Cwd}
		r.Args = map[string]any{"command": commandText(p.Command), "cwd": p.Cwd}
	case appserver.ReqFileChangeApproval, appserver.ReqApplyPatchApproval:
		r.Subject = "fs.write"
		if p.GrantRoot != "" {
			r.Paths = append(r.Paths, p.GrantRoot)
		}
		for path := range p.Changes {
			r.Paths = append(r.Paths, path)
		}
		r.Args = map[string]any{"files": len(p.Changes)}
	default:
		return false, ""
	}
	decision := host.NativeApproval(ctx, r)
	return decision.Refused, decision.Reason
}

// commandText renders a command given as a string or an argv array.
func commandText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var argv []string
	if json.Unmarshal(raw, &argv) == nil {
		return strings.Join(argv, " ")
	}
	return ""
}
