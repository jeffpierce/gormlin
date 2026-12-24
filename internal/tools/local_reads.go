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
	answered    map[string]toolperm.Verdict // Asks the operator allowed in this call
}
type localReadsKey struct{}

func (r *Registry) withLocalReads(ctx context.Context, e ExecutionContext, o Origin, c ToolCall, family, action string, args map[string]any) context.Context {
	if family != "browser" && !(family == "dag" && (action == "review_publish" || action == "review_show" || action == "run_artifacts_publish")) {
		return ctx
	}
	r.mu.RLock()
	a := r.permission
	r.mu.RUnlock()
	if a == nil {
		return ctx
	}
	req := permissionRequest(ctx, e, o, c, family, action, args, Resource{})
	req.LocalRead, req.Subjects = true, toolperm.SubjectChain("fs", "read", "", "")
	if rules, ok := a.(PathRuleAuthority); ok && len(rules.PathScopes(e.OperatorGrant, req)) == 0 {
		return ctx
	}
	// As with nested authorization, do not wait for our own handler to drain.
	if e.ParkForOperator != nil && e.EnterTool != nil {
		e.EnterTool = func(ctx context.Context, id string, _ bool) (func(context.Context) error, error) {
			return e.ParkForOperator(ctx, id)
		}
	}
	return context.WithValue(ctx, localReadsKey{}, &localReads{authority: a, execution: e, call: c,
		request: req, publication: family == "dag", answered: map[string]toolperm.Verdict{}})
}

func localReadsFrom(ctx context.Context) *localReads {
	g, _ := ctx.Value(localReadsKey{}).(*localReads)
	return g
}

// HasLocalReadRules reports a call subject to folder rules in addition to
// any Project boundary. It is false for the operator's own browser.
func HasLocalReadRules(ctx context.Context) bool { return localReadsFrom(ctx) != nil }

func (g *localReads) answer(path string) toolperm.Verdict {
	g.mu.Lock()
	defer g.mu.Unlock()
	path = filepath.Clean(path)
	if answer, ok := g.answered[path]; ok || g.publication {
		return answer
	}
	for name, answer := range g.answered { // Chromium may change the drive letter's case
		if samePath(name, path) {
			return answer
		}
	}
	return toolperm.Verdict{}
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
			return nil, RefuseProjectRead(ctx, "tools", localReadsFrom(ctx).call.Name, v)
		}
		s := b.spotAt(v.Path, v.checked)
		return &CallPlace{lexical: path, Path: s.path, Info: s.info, Folder: s.folder, FolderInfo: s.holds}, nil
	}
	return placeAt(path), nil
}

// AdmitLocalReads checks the entire manifest before any file content is read.
// A later Deny wins even over an earlier Ask.
func AdmitLocalReads(ctx context.Context, paths ...string) error {
	g := localReadsFrom(ctx)
	if g == nil {
		return nil
	}
	type ask struct {
		path    string
		request toolperm.Request
		verdict toolperm.Verdict
	}
	var asks []ask
	for _, path := range paths {
		p, err := localPlace(ctx, path)
		if err != nil {
			return err
		}
		req, v := g.evaluate(ctx, p)
		if v.Outcome == toolperm.Deny {
			return g.refuse(ctx, v, "permission_rule_denied")
		}
		if v.Outcome == toolperm.Ask {
			asks = append(asks, ask{p.lexical, req, v})
		}
	}
	for _, ask := range asks {
		if g.answer(ask.path).Answers(ask.verdict) {
			continue
		}
		if refused := settleAdmittedPermission(ctx, g.authority, g.execution, g.call, ask.request, ask.verdict, nil); refused != nil {
			if refused.Failure != nil && refused.Failure.Cause.Type == "permission_rule_denied" {
				return g.refuse(ctx, ask.verdict, "permission_rule_denied")
			}
			return &permissionResultError{result: *refused}
		}
		g.mu.Lock()
		g.answered[ask.path] = ask.verdict
		g.mu.Unlock()
	}
	return nil
}

// CheckLocalRead decides whether the agent may read path, by the Project
// boundary and the folder rules. It is also safe in the synchronous browser
// navigation gate:
// it never asks and never waits for the tool thread to finish asking.
func CheckLocalRead(ctx context.Context, path string) error {
	g := localReadsFrom(ctx)
	if g == nil {
		return CheckProjectRead(ctx, "tools", "read", path)
	}
	p, err := localPlace(ctx, path)
	if err != nil {
		return err
	}
	_, v := g.evaluate(ctx, p)
	if v.Outcome == toolperm.Deny {
		return g.refuse(ctx, v, "permission_rule_denied")
	}
	if v.Outcome == toolperm.Ask && !g.answer(path).Answers(v) {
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
	return CheckLocalRead(ctx, path)
}

func (g *localReads) refuse(ctx context.Context, v toolperm.Verdict, cause string) error {
	slog.InfoContext(ctx, "local file read refused by permission rules", "module", "tools", "receipt", true,
		"operation_id", g.request.OperationID, "tool_call_id", g.call.ID, "subject", g.request.Subject(),
		"decision", "refused", "cause", cause, "rule", v.RuleKey, "config_revision", v.Revision)
	reason := "The operator's permission rules do not allow this local file read."
	switch cause {
	case "unanswered_local_read":
		reason = "This local file needs permission. Navigate to it by name so the operator can be asked."
	case "local_read_replaced":
		reason = "The local file or folder changed since the permission decision. Try again."
	}
	result := refusalOf(g.call.ID, cause, reason)
	return &permissionResultError{result: *result}
}

// OpenLocalFolder opens a folder a browser page lists, as an fs walk does.
func OpenLocalFolder(ctx context.Context, path string) (*DirHandle, ReadVerdict, error) {
	if b := ReadBoundaryFrom(ctx); b != nil {
		verdict := b.Check(path)
		if !verdict.Allowed {
			return nil, verdict, nil
		}
		return b.OpenDir(verdict, path)
	}
	real := scopePath(path, nil)
	root, err := openRealRoot(real)
	if err != nil {
		return nil, ReadVerdict{}, err
	}
	verdict := ReadVerdict{Allowed: true, Path: real}
	return &DirHandle{root: root, verdict: verdict}, verdict, nil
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
