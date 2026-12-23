package tools

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// Palace handlers authorize their resolved typed targets before effects. Do not
// decide their scoped permissions from incomplete wire arguments here.
func (r *Registry) admitUnresolvedPermission(ctx context.Context, call ToolCall, execution ExecutionContext, origin Origin,
	family, action string, args map[string]any, resource Resource, boundApproval *string) *ToolResult {
	if strings.HasPrefix(family, "palace_") {
		return nil
	}
	return r.admitPermission(ctx, call, execution, origin, family, action, args, resource, boundApproval)
}

// Preserve the already-normalized refusal, including host cancellation metadata.
type permissionResultError struct{ result ToolResult }

func (e *permissionResultError) Error() string                 { return e.result.Content }
func (e *permissionResultError) ToolFailureEvidence() *Failure { return e.result.Failure }

type palacePermissionGate struct {
	previous  seam.PalaceGate
	authority PermissionAuthority
	execution ExecutionContext
	origin    Origin
	call      ToolCall
	preview   string
}

func (g *palacePermissionGate) Visible(database string) bool {
	return g.previous == nil || g.previous.Visible(database)
}

func (g *palacePermissionGate) Authorize(ctx context.Context, access seam.PalaceAccessRequest) error {
	if g.previous != nil {
		if err := g.previous.Authorize(ctx, access); err != nil {
			return err
		}
	}
	dbs := access.Databases
	if len(dbs) == 0 {
		dbs = []string{""}
	}
	requests := make([]toolperm.Request, 0, len(dbs))
	verdicts := make([]toolperm.Verdict, 0, len(dbs))
	seen := map[string]bool{}
	// Evaluate each target independently: a specific allow on one database
	// cannot mask an ask or deny on another. Refuse before raising any cards.
	for _, db := range dbs {
		if seen[db] {
			continue
		}
		seen[db] = true
		req := toolperm.Request{Agent: string(g.execution.StandingAgentID), Preview: g.preview,
			ConversationID: g.origin.ConversationID, OperationID: g.origin.OperationID, ToolCallID: g.call.ID,
			Subjects: toolperm.SubjectChain(access.Family, access.Action, "", "")}
		if db != "" {
			req.Scopes = []string{"palace_db:" + db}
		}
		v := inheritedVerdict(ctx, g.execution, g.authority, req, g.authority.Evaluate(req))
		if db != "" {
			v.GrantScope = req.Scopes[0]
		}
		if v.Outcome == toolperm.Deny {
			refused := settlePermission(ctx, g.authority, g.execution, g.call, req, v)
			return &permissionResultError{result: *refused}
		}
		requests, verdicts = append(requests, req), append(verdicts, v)
	}
	var boundApprovals map[int]string
	for i, req := range requests {
		v := verdicts[i]
		var refused *ToolResult
		if v.HasBoundConversationApproval() || v.ConversationApprovalID() != "" {
			var id string
			refused = settleAdmittedPermission(ctx, g.authority, g.execution, g.call, req, v, &id)
			if id != "" {
				if boundApprovals == nil {
					boundApprovals = make(map[int]string)
				}
				boundApprovals[i] = id
			}
		} else {
			refused = settlePermission(ctx, g.authority, g.execution, g.call, req, v)
		}
		if refused != nil {
			return &permissionResultError{result: *refused}
		}
	}
	// A later database can have waited for its own answer. A grant used
	// earlier in this group may have been revoked while that card was open.
	for i, id := range boundApprovals {
		req := requests[i]
		live := inheritedVerdict(ctx, g.execution, g.authority, req, g.authority.Evaluate(req))
		if live.ConversationApprovalID() != id {
			refused := refusalOf(g.call.ID, "operator_grant_revoked", "The operator’s permissions changed while this action waited. No action was taken.")
			return &permissionResultError{result: *refused}
		}
	}
	return ctx.Err()
}

// Keep the normal host-call fence while decoding/resolving. If a typed target
// needs an operator wait, release that fence before the wait drains host calls,
// then reacquire it before execution. The completion closure owns the current
// fence, including cancellation/error paths. The outer router owns this gate;
// its nested Registry.Run must not replace it with a nil EnterTool callback.
func (r *Registry) invokePermissionHandler(ctx context.Context, h registeredHandler, call ToolCall,
	complete func(context.Context) error, execution ExecutionContext, origin Origin, family string, args map[string]any) (ToolResult, error) {
	r.mu.RLock()
	authority := r.permission
	r.mu.RUnlock()
	previous := seam.PalaceGateFrom(ctx)
	if existing, ok := previous.(*palacePermissionGate); ok && existing.call.ID == call.ID {
		return invokeHandler(ctx, h, call, complete)
	}
	if authority == nil || !strings.HasPrefix(family, "palace_") {
		return invokeHandler(ctx, h, call, complete)
	}
	current := complete
	if enter := execution.EnterTool; enter != nil {
		execution.EnterTool = func(waitCtx context.Context, id string, wait bool) (func(context.Context) error, error) {
			if err := safeToolCompletion(current, waitCtx); err != nil {
				return nil, err
			}
			current = nil
			done, err := enter(waitCtx, id, wait)
			if err != nil {
				return nil, err
			}
			return func(resumeCtx context.Context) error {
				if err := safeToolCompletion(done, resumeCtx); err != nil {
					return err
				}
				var err error
				current, err = enter(resumeCtx, id, false)
				return err
			}, nil
		}
	}
	gate := &palacePermissionGate{previous: previous, authority: authority, execution: execution,
		origin: origin, call: call, preview: callPreview(call.Name, args)}
	return invokeHandler(seam.WithPalaceGate(ctx, gate), h, call, func(doneCtx context.Context) error {
		return safeToolCompletion(current, doneCtx)
	})
}
