package message

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// attachNativeApproval lets a provider's own approvals (Codex commands and
// patches) consult the same toolperm authority tool calls do: Deny refuses,
// Ask raises the operator's card, anything else leaves the tier to decide.
func (a *Authority) attachNativeApproval(dispatchCtx context.Context, op *opState, host *seam.HostToolControl) {
	if host == nil || a.toolRegistry == nil {
		return
	}
	authority := a.toolRegistry.PermissionAuthority()
	if authority == nil {
		return
	}
	host.NativeApproval = func(adapterCtx context.Context, r seam.NativeApprovalRequest) (decision seam.NativeApprovalDecision) {
		ctx, cancel := hostToolContext(dispatchCtx, adapterCtx)
		defer cancel()
		family, action := "exec", "run"
		if r.Subject == "fs.write" {
			family, action = "fs", "write"
		}
		var roots []string
		if op.workspaceRoot != "" {
			roots = []string{op.workspaceRoot}
		}
		req := toolperm.Request{Subjects: toolperm.SubjectChain(family, action, "", ""),
			Agent: string(op.standingAgentID), Scopes: tools.PermissionPathScopes(r.Paths, roots),
			Preview: tools.PermissionPreview(family, r.Args), ConversationID: string(op.conversationID),
			OperationID: string(op.operationID), ToolCallID: r.CallID}
		verdict := authority.Evaluate(req)
		log := a.logWith(op.operationID, op.traceID)
		switch verdict.Outcome {
		case toolperm.Allow:
			return seam.NativeApprovalDecision{}
		case toolperm.Deny:
			log.Info("message: native approval denied by permission rule", "receipt", true, "subject", r.Subject,
				"tool_call_id", r.CallID, "rule", verdict.RuleKey, "scope", verdict.Scope, "config_revision", verdict.Revision)
			return seam.NativeApprovalDecision{Refused: true, Reason: tools.CodeToolPermissionDenied + ": " + verdict.Reason}
		}
		finish, err := a.enterOperatorWait(ctx, op, r.CallID)
		if err != nil {
			return seam.NativeApprovalDecision{Refused: true, Reason: "the permission card could not be raised: " + err.Error()}
		}
		asked, askErr := authority.Ask(ctx, req, verdict, "Codex asks Gormlin to approve this action.")
		if doneErr := finish(ctx); doneErr != nil {
			askErr = errors.Join(askErr, doneErr)
		}
		if askErr != nil {
			return seam.NativeApprovalDecision{Refused: true, Reason: fmt.Sprintf("the permission card did not settle: %v", askErr)}
		}
		if !asked.Allowed {
			return seam.NativeApprovalDecision{Refused: true, Reason: tools.CodeToolPermissionDenied + ": " + asked.Reason}
		}
		return seam.NativeApprovalDecision{}
	}
}
