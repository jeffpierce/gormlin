package tools

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// localReads belongs to one browser action or publication. A browser can
// call back from another thread, even after the tool returns. Only the tool
// thread may park for a question; callbacks only consult completed decisions.
type localReads struct {
	authority   PermissionAuthority
	execution   ExecutionContext
	call        ToolCall
	request     toolperm.Request
	publication bool
	mu          sync.Mutex
	decided     map[string]localDecision
}
type localDecision struct {
	place  *CallPlace
	answer toolperm.Verdict
	bound  string
}
type localReadsKey struct{}

func (r *Registry) withLocalReads(ctx context.Context, e ExecutionContext, o Origin, c ToolCall, family, action string, args map[string]any) context.Context {
	if family != "browser" && !(family == "dag" && (action == "review_publish" || action == "run_artifacts_publish")) {
		return ctx
	}
	r.mu.RLock()
	a := r.permission
	r.mu.RUnlock()
	if a == nil {
		return ctx
	}
	req := permissionRequest(ctx, e, o, c, family, action, args, Resource{})
	req.LocalRead = true
	if rules, ok := a.(PathRuleAuthority); ok {
		paths := req
		paths.Subjects = append(toolperm.SubjectChain("fs", "read", "", ""), req.Subjects...)
		if len(rules.PathScopes(e.OperatorGrant, paths)) == 0 {
			return ctx
		}
	}
	// As with nested authorization, do not wait for our own handler to drain.
	if e.ParkForOperator != nil && e.EnterTool != nil {
		e.EnterTool = func(ctx context.Context, id string, _ bool) (func(context.Context) error, error) {
			return e.ParkForOperator(ctx, id)
		}
	}
	return context.WithValue(ctx, localReadsKey{}, &localReads{authority: a, execution: e, call: c,
		request: req, publication: family == "dag", decided: map[string]localDecision{}})
}

func localReadsFrom(ctx context.Context) *localReads {
	g, _ := ctx.Value(localReadsKey{}).(*localReads)
	return g
}

// HasLocalReadRules reports a call subject to folder rules in addition to
// any Project boundary. It is false for the operator's own browser.
func HasLocalReadRules(ctx context.Context) bool { return localReadsFrom(ctx) != nil }

// LocalFilePlace is where path leads now, links and junctions followed: the
// path the folder rules are matched with.
func LocalFilePlace(path string) string { return placeAt(filepath.Clean(path)).Path }

func (g *localReads) lookup(path string) localDecision {
	g.mu.Lock()
	defer g.mu.Unlock()
	path = filepath.Clean(path)
	if d, ok := g.decided[path]; ok || g.publication {
		return d
	}
	for name, d := range g.decided { // Chromium may change the drive letter's case
		if samePath(name, path) {
			return d
		}
	}
	return localDecision{}
}

func (g *localReads) evaluate(ctx context.Context, p *CallPlace) (toolperm.Request, toolperm.Verdict) {
	req := g.request
	seen := seenAt{}
	p.addTo(seen)
	req.Covers = seen.covers
	req.Scopes = []string{"path:" + p.Path}
	// Git also reads the literal entry from the tree and index. A link in
	// today's checkout cannot give away history at a protected name.
	if g.publication && !samePath(p.lexical, p.Path) {
		req.Scopes = append(req.Scopes, "path:"+p.lexical)
	}
	return req, inheritedVerdict(ctx, g.execution, g.authority, req, g.authority.Evaluate(req))
}

func localPlace(ctx context.Context, path string) (*CallPlace, error) {
	path = filepath.Clean(path)
	if b := ReadBoundaryFrom(ctx); b != nil {
		v := b.Check(path)
		if !v.Allowed {
			return nil, RefuseProjectRead(ctx, "tools", localReadsFrom(ctx).request.Subject(), v)
		}
		s := b.spotAt(v.Path, v.checked)
		return &CallPlace{lexical: path, Path: s.path, Info: s.info, Folder: s.folder, FolderInfo: s.holds}, nil
	}
	return placeAt(path), nil
}

// AdmitLocalReads checks the entire manifest before any file content is read.
// A later Deny wins even over an earlier Ask. A second pass at the source
// catches paths inferred by the host rather than supplied by the agent.
func AdmitLocalReads(ctx context.Context, paths ...string) error {
	g := localReadsFrom(ctx)
	if g == nil {
		return nil
	}
	var pending []*CallPlace
	for _, path := range paths {
		p, err := localPlace(ctx, path)
		if err != nil {
			return err
		}
		if old := g.lookup(path); old.place != nil {
			if err := g.confirm(ctx, p, old); err != nil {
				return err
			}
			continue
		}
		_, v := g.evaluate(ctx, p)
		if v.Outcome == toolperm.Deny {
			return g.refuse(ctx, v, "permission_rule_denied")
		}
		pending = append(pending, p)
	}
	for _, p := range pending {
		if g.lookup(p.lexical).place != nil {
			continue
		}
		req, v := g.evaluate(ctx, p)
		if v.Outcome == toolperm.Deny {
			return g.refuse(ctx, v, "permission_rule_denied")
		}
		bound := v.ConversationApprovalID()
		if v.Outcome == toolperm.Ask {
			if req.ConversationID == "" || g.execution.AcceptedOrigin == nil || g.execution.EnterTool == nil {
				return g.refuse(ctx, v, "no_operator_conversation")
			}
			if refused := settleAdmittedPermission(ctx, g.authority, g.execution, g.call, req, v, &bound); refused != nil {
				if refused.Failure != nil && refused.Failure.Cause.Type == "permission_rule_denied" {
					return g.refuse(ctx, v, "permission_rule_denied")
				}
				return &permissionResultError{result: *refused}
			}
		}
		g.mu.Lock()
		g.decided[p.lexical] = localDecision{place: p, answer: v, bound: bound}
		g.mu.Unlock()
	}
	for _, path := range paths {
		if err := CheckLocalRead(ctx, path); err != nil {
			return err
		}
	}
	return nil
}

// CheckLocalRead is also safe in the synchronous browser navigation gate:
// it never asks and never waits for the tool thread to finish asking.
func CheckLocalRead(ctx context.Context, path string) error {
	g := localReadsFrom(ctx)
	if g == nil {
		return nil
	}
	p, err := localPlace(ctx, path)
	if err != nil {
		return err
	}
	return g.confirm(ctx, p, g.lookup(path))
}

func (g *localReads) confirm(ctx context.Context, p *CallPlace, old localDecision) error {
	_, v := g.evaluate(ctx, p)
	if v.Outcome == toolperm.Deny {
		return g.refuse(ctx, v, "permission_rule_denied")
	}
	if old.bound != "" && v.ConversationApprovalID() != old.bound {
		return g.refuse(ctx, v, "operator_grant_revoked")
	}
	if g.publication && old.place == nil {
		return g.refuse(ctx, v, "local_read_replaced")
	}
	if was := old.place; was != nil && (!samePath(was.Path, p.Path) || !sameEntry(was.FolderInfo, p.FolderInfo) || !sameEntry(was.Info, p.Info)) {
		return g.refuse(ctx, v, "local_read_replaced")
	}
	if v.Outcome == toolperm.Ask && !old.answer.Answers(v) {
		if old.place != nil {
			return g.refuse(ctx, v, "permission_rule_changed")
		}
		return g.refuse(ctx, v, "unanswered_local_read")
	}
	return nil
}

// ConfirmLocalFile checks the opened handle before any bytes leave it.
func ConfirmLocalFile(ctx context.Context, path string, file *os.File) error {
	g := localReadsFrom(ctx)
	if g == nil {
		return nil
	}
	p, err := localPlace(ctx, path)
	if err != nil {
		return err
	}
	if !p.holds(file, func(os.FileInfo) bool { return false }) {
		return g.refuse(ctx, toolperm.Verdict{}, "local_read_replaced")
	}
	return g.confirm(ctx, p, g.lookup(path))
}

func (g *localReads) refuse(ctx context.Context, v toolperm.Verdict, cause string) error {
	slog.InfoContext(ctx, "local file read refused by permission rules", "module", "tools", "receipt", true,
		"operation_id", g.request.OperationID, "tool_call_id", g.call.ID, "subject", g.request.Subject(),
		"decision", "refused", "cause", cause, "rule", v.RuleKey, "config_revision", v.Revision)
	reason := "The operator's permission rules do not allow this local file read."
	switch cause {
	case "unanswered_local_read":
		reason = "This local file needs permission. Navigate to it by name so the operator can be asked."
	case "permission_rule_changed", "operator_grant_revoked":
		reason = "The operator's permissions changed since this read was approved. Try again."
	case "local_read_replaced":
		reason = "The local file or folder changed since the permission decision. Try again."
	case "no_operator_conversation":
		reason = "This local file needs permission and this call has no operator conversation to ask."
	}
	result := refusalOf(g.call.ID, cause, reason)
	result.Failure.OperatorActionable = cause == "no_operator_conversation"
	return &permissionResultError{result: *result}
}

// OpenLocalFolder binds a browser folder listing to the same kind of held
// directory as an fs walk. The browser also compares it to the page handle.
func OpenLocalFolder(ctx context.Context, path string) (*DirHandle, ReadVerdict, error) {
	if b := ReadBoundaryFrom(ctx); b != nil {
		verdict := b.Check(path)
		if !verdict.Allowed {
			return nil, verdict, nil
		}
		return b.OpenDir(verdict, path)
	}
	p := placeAt(path)
	dir, ok, err := openRecorded(&decidedSpot{folder: p.Path, holds: p.Info, unnamed: !p.named})
	if !ok {
		return nil, replacedVerdict(path, p.Path, notTheDecidedPlace), nil
	}
	return dir, ReadVerdict{Allowed: true, Path: p.Path}, err
}

// LocalEntryAllowed decides what the held folder saw, not a fresh lookup
// under a name that could already lead to a different folder.
func LocalEntryAllowed(ctx context.Context, entry ReadVerdict) bool {
	g := localReadsFrom(ctx)
	if g == nil {
		return true
	}
	if entry.missing != nil || entry.checked == nil {
		return false
	}
	p := &CallPlace{Path: entry.Path, Info: entry.checked}
	_, v := g.evaluate(ctx, p)
	if v.Outcome != toolperm.Allow {
		slog.DebugContext(ctx, "browser folder entry omitted by permission rules", "module", "tools",
			"operation_id", g.request.OperationID, "tool_call_id", g.call.ID, "subject", g.request.Subject(),
			"outcome", v.Outcome, "rule", v.RuleKey, "config_revision", v.Revision)
		return false
	}
	return true
}
