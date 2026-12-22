package tools

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// PathRuleAuthority is a PermissionAuthority that can name the paths its rules
// are about. An authority that wraps another has to pass this on.
type PathRuleAuthority interface {
	PathScopes(*seam.OperatorGrantSnapshot, toolperm.Request) []string
}

var _ PathRuleAuthority = (*toolperm.Authority)(nil)

// walkCall is one fs list, search, delete or move as the permission authority
// sees it, at every access level: the entries it meets are decided as a direct
// call of the same action would be.
type walkCall struct {
	paths     func() []string
	evaluate  func(paths ...string) toolperm.Verdict
	operator  func(path string) string // the path the operator's own rules see
	operation string
	action    string
	answered  []toolperm.Verdict // Asks the operator allowed in this call
}

type walkCallKey struct{}

func (r *Registry) withWalkCall(ctx context.Context, execution ExecutionContext, origin Origin, call ToolCall, family, action string) context.Context {
	r.mu.RLock()
	authority := r.permission
	r.mu.RUnlock()
	if authority == nil || family != "fs" || action != "list" && action != "search" && action != "delete" && action != "move" {
		return ctx
	}
	rules, ok := authority.(PathRuleAuthority)
	if !ok {
		slog.WarnContext(ctx, "fs walk cannot see the operator's folder rules", "module", "tools", "action", action,
			"operation_id", origin.OperationID, "cause", "the permission authority does not name its path rules", "effect", "denied entries inside a folder are not seen")
		return ctx
	}
	req := permissionRequest(ctx, execution, origin, call, family, action, nil, Resource{})
	return context.WithValue(ctx, walkCallKey{}, &walkCall{operation: origin.OperationID, action: action,
		paths:    func() []string { return rules.PathScopes(execution.OperatorGrant, req) },
		operator: func(path string) string { return toolperm.OperatorPath(execution.OperatorGrant, path) },
		evaluate: func(paths ...string) toolperm.Verdict {
			at := req
			at.Scopes = nil
			for _, path := range paths {
				at.Scopes = append(at.Scopes, "path:"+path)
			}
			return inheritedVerdict(ctx, execution, authority, at, authority.Evaluate(at))
		}})
}

func walkCallFrom(ctx context.Context) *walkCall {
	call, _ := ctx.Value(walkCallKey{}).(*walkCall)
	return call
}

func (c *walkCall) answeredYes(verdict toolperm.Verdict) bool {
	return slices.ContainsFunc(c.answered, func(answered toolperm.Verdict) bool { return sameAsk(answered, verdict) })
}

// allows is the decision about an entry the call meets. It never asks the
// operator: an Ask holds only when it was already answered for this call.
func (c *walkCall) allows(verdict toolperm.Verdict) bool {
	return verdict.Outcome == toolperm.Allow || verdict.Outcome == toolperm.Ask && c.answeredYes(verdict)
}

// HasPathRules reports an fs call that a rule on some path can decide.
func HasPathRules(ctx context.Context) bool {
	call := walkCallFrom(ctx)
	return call != nil && len(call.paths()) > 0
}

// WalkRules decides the entries of one walk. The decision can only change at
// a path a rule names, so the authority is asked there and every other entry
// has the decision of its folder.
type WalkRules struct {
	call        *walkCall
	root        string
	points      []rulePoint
	files       bool            // a rule can be about a single file
	shown       map[string]bool // by real path of a folder
	left, asked int
	evaluated   int
	rules       []string
}

// rulePoint is a path a rule names, compared the way pathid.Covers does: by
// file identity, or by spelling when nothing is there.
type rulePoint struct {
	raw, path string
	info      os.FileInfo
}

// NewWalkRules is nil when no rule on a path can decide the walk. The call was
// admitted for root; real is where it leads, "" when that is not known yet.
func NewWalkRules(ctx context.Context, root, real string) *WalkRules {
	if !HasPathRules(ctx) {
		return nil
	}
	if real == "" {
		real = scopePath(root, nil)
	}
	w := &WalkRules{call: walkCallFrom(ctx), root: real, shown: map[string]bool{real: true}}
	for _, raw := range w.call.paths() {
		point := rulePoint{raw: filepath.Clean(raw)}
		point.path, _ = pathid.ResolveLenient(raw)
		if point.info, _ = os.Stat(raw); point.info == nil {
			point.info, _ = os.Stat(point.path)
		}
		w.files = w.files || point.info == nil || !point.info.IsDir()
		w.points = append(w.points, point)
	}
	w.files = w.files || w.call.operator(real) != real
	return w
}

// Root is where the walk's root leads.
func (w *WalkRules) Root() string { return w.root }

// JudgesFiles reports whether a plain file can be decided otherwise than the
// folder that holds it.
func (w *WalkRules) JudgesFiles() bool { return w.files }

// ShowsPlain decides an entry that is no link, in a folder the walk shows.
// real is its real path.
func (w *WalkRules) ShowsPlain(real string, info fs.FileInfo) bool {
	return !w.ruledAt(real, info) || w.decide(real)
}

// ShowsLink decides what an entry leads to, by the real path of that.
func (w *WalkRules) ShowsLink(real string) bool {
	var passed []string
	shown := false
	for at := real; ; at = filepath.Dir(at) {
		if known, ok := w.shown[at]; ok {
			shown = known
			break
		}
		info, _ := os.Stat(at)
		if filepath.Dir(at) == at || w.ruledAt(at, info) {
			shown = w.decide(at)
			w.shown[at] = shown
			break
		}
		if at != real {
			passed = append(passed, at)
		}
	}
	for _, folder := range passed {
		w.shown[folder] = shown
	}
	return shown
}

// ShowsPath is ShowsLink for a path as the caller names it.
func (w *WalkRules) ShowsPath(path string) bool { return w.ShowsLink(scopePath(path, nil)) }

// ShownBelow returns the paths inside a folder that is left out which a more
// exact rule still allows, relative to it. The walk goes to them directly.
func (w *WalkRules) ShownBelow(real string) []string {
	var below []string
	for _, point := range w.points {
		for _, folder := range []string{real, w.call.operator(real)} {
			rel, inside := strings.CutPrefix(point.path, strings.TrimSuffix(folder, string(filepath.Separator))+string(filepath.Separator))
			if inside && rel != "" && point.info != nil && !slices.Contains(below, rel) && w.decide(filepath.Join(real, rel)) {
				below = append(below, rel)
			}
		}
	}
	slices.Sort(below)
	return slices.DeleteFunc(slices.Clone(below), func(rel string) bool {
		return slices.ContainsFunc(below, func(above string) bool {
			return strings.HasPrefix(rel, above+string(filepath.Separator))
		})
	})
}

func (w *WalkRules) ruledAt(real string, info fs.FileInfo) bool {
	if w.namedBy(real, info) {
		return true
	}
	seen := w.call.operator(real)
	if seen == real {
		return false
	}
	info, _ = os.Stat(seen)
	return w.namedBy(seen, info)
}

func (w *WalkRules) namedBy(path string, info fs.FileInfo) bool {
	for i := range w.points {
		point := &w.points[i]
		if point.info == nil {
			if path == point.raw || path == point.path {
				return true
			}
		} else if info != nil && info.IsDir() == point.info.IsDir() && os.SameFile(info, point.info) {
			return true
		}
	}
	return false
}

// decide asks the authority.
func (w *WalkRules) decide(real string) bool {
	w.evaluated++
	verdict := w.call.evaluate(real)
	if w.call.allows(verdict) {
		return true
	}
	if verdict.Outcome == toolperm.Ask {
		w.asked++
	}
	if !slices.Contains(w.rules, verdict.RuleKey) {
		w.rules = append(w.rules, verdict.RuleKey)
	}
	slog.Debug("fs walk path not permitted", "module", "tools", "operation_id", w.call.operation, "action", w.call.action,
		"path", boundedTarget(real), "outcome", verdict.Outcome, "source", verdict.Source, "rule", verdict.RuleKey, "config_revision", verdict.Revision)
	return false
}

// LeaveOut counts an entry the walk does not show.
func (w *WalkRules) LeaveOut() { w.left++ }

// Notice says how many entries were left out; empty for none.
func (w *WalkRules) Notice() string {
	if w == nil || w.left == 0 {
		return ""
	}
	subject := fmt.Sprintf("%d entries are", w.left)
	if w.left == 1 {
		subject = "1 entry is"
	}
	return subject + " closed to this agent by the operator's permission rules and left out"
}

// Log records what the rules did to the walk.
func (w *WalkRules) Log(ctx context.Context) {
	if w == nil {
		return
	}
	slog.InfoContext(ctx, "fs walk decided by the operator's permission rules", "module", "tools", "receipt", true,
		"operation_id", w.call.operation, "action", w.call.action, "left_out", w.left, "unanswered_asks", w.asked,
		"path_rules", len(w.points), "rules", w.rules, "evaluations", w.evaluated)
}
