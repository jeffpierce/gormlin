package tools

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// PathRuleAuthority is a PermissionAuthority that can name the paths its rules
// are about. An authority that wraps another has to pass this on.
type PathRuleAuthority interface {
	PathScopes(*seam.OperatorGrantSnapshot, toolperm.Request) []string
	// ClosingRules are the rules at Deny or Ask on a path, for any action.
	ClosingRules(*seam.OperatorGrantSnapshot, toolperm.Request) []toolperm.ClosingRule
}

var _ PathRuleAuthority = (*toolperm.Authority)(nil)

// walkCall is one fs call as the permission authority sees it, at every access
// level: the entries it meets are decided as a direct call of the same action
// would be.
type walkCall struct {
	paths func() []string // that decide the call, for a move also those about reading
	// closedToRead reports that a rule about no path keeps reading at Deny or Ask.
	closedToRead func() bool
	closing      func() []toolperm.ClosingRule // at Deny or Ask, for any action
	// evaluateBy asks the rules about paths, compared by covers, and about what
	// is held by the links the call takes. reads are the scopes a move takes
	// something from: the rules on reading decide about those as well.
	evaluateBy func(covers func(rulePath, callPath string) bool, held []toolperm.HeldPath, reads []string, paths ...string) toolperm.Verdict
	operator   func(path string) string // the path the operator's own rules see
	checkout   string                   // where operator starts to give another path, empty for nowhere
	operation  string
	action     string
	answered   []toolperm.Verdict // Asks the operator allowed in this call
	places     []*CallPlace       // what was decided about, with no read boundary
	held       bool               // it works through open folders, to its end
}

type walkCallKey struct{}

func (r *Registry) withWalkCall(ctx context.Context, execution ExecutionContext, origin Origin, call ToolCall, family, action string) context.Context {
	r.mu.RLock()
	authority := r.permission
	r.mu.RUnlock()
	if family == "artifact" {
		family, action = "fs", "read" // it takes its source file by the fs.read rules
	}
	if authority == nil || family != "fs" {
		return ctx
	}
	rules, ok := authority.(PathRuleAuthority)
	if !ok {
		slog.WarnContext(ctx, "fs call cannot see the operator's folder rules", "module", "tools", "action", action,
			"operation_id", origin.OperationID, "cause", "the permission authority does not name its path rules", "effect", "denied entries inside a folder are not seen, and a path swapped after the decision is not noticed")
		return ctx
	}
	req := permissionRequest(ctx, execution, origin, call, family, action, nil, Resource{})
	paths := func() []string {
		paths := rules.PathScopes(execution.OperatorGrant, req)
		if action == "move" {
			read := req
			read.Subjects = toolperm.SubjectChain("fs", "read", "", "")
			for _, path := range rules.PathScopes(execution.OperatorGrant, read) {
				if !slices.Contains(paths, path) {
					paths = append(paths, path)
				}
			}
		}
		return paths
	}
	return context.WithValue(ctx, walkCallKey{}, &walkCall{operation: origin.OperationID, action: action,
		paths:   paths,
		closing: func() []toolperm.ClosingRule { return rules.ClosingRules(execution.OperatorGrant, req) },
		closedToRead: func() bool {
			read := req
			read.Subjects = toolperm.SubjectChain("fs", "read", "", "")
			return inheritedVerdict(ctx, execution, authority, read, authority.Evaluate(read)).Outcome != toolperm.Allow
		},
		checkout: toolperm.OperatorCheckout(execution.OperatorGrant),
		operator: func(path string) string { return toolperm.OperatorPath(execution.OperatorGrant, path) },
		evaluateBy: func(covers func(string, string) bool, held []toolperm.HeldPath, reads []string, paths ...string) toolperm.Verdict {
			at := req
			at.Covers, at.Held, at.Reads = covers, held, reads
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
	return slices.ContainsFunc(c.answered, func(answered toolperm.Verdict) bool { return answered.Answers(verdict) })
}

// allows is the decision about an entry the call meets. It never asks the
// operator: an Ask holds only when it was already answered for this call.
func (c *walkCall) allows(verdict toolperm.Verdict) bool {
	return verdict.Outcome == toolperm.Allow || verdict.Outcome == toolperm.Ask && c.answeredYes(verdict)
}

// HasPathRules reports an fs call that is held to the places it was decided
// about: a rule on some path can decide it, or it is a move and a rule about no
// path keeps reading at Deny or Ask. Such a rule lets a link go and not the file
// that another program puts in its place.
func HasPathRules(ctx context.Context) bool {
	call := walkCallFrom(ctx)
	return call != nil && (call.ruledByPath() || call.action == "move" && call.closedToRead())
}

// ruledByPath reports a rule on some path that can decide the call: one for its
// action, for a move also one for reading, or one that needs a link the call
// could take away.
func (c *walkCall) ruledByPath() bool { return len(c.paths()) > 0 || c.canTakeLinks() }

// WalkRules decides the entries of one walk. The decision can only change at
// a path a rule names and at the root of a worker's checkout, where another
// place is judged, so the authority is asked there and every other entry has
// the decision of its folder.
type WalkRules struct {
	call        *walkCall
	root        string
	place       *CallPlace // nil when real was given: something else holds the root
	points      []rulePoint
	names       map[string]struct{} // see nameRules
	files       bool                // a rule was about a single file, or about nothing yet
	shown       map[string]bool     // by real path of a folder
	left, asked int
	byName      int // entries at a rule's path that were not there when the walk began
	evaluated   int
	rules       []string
}

// rulePoint is a path a rule names, or the root of the checkout, and what was
// there when the walk began.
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
	var place *CallPlace
	if real == "" {
		place = walkCallFrom(ctx).placeToOpen(root)
		real = place.Path
	}
	w := &WalkRules{call: walkCallFrom(ctx), root: real, place: place, shown: map[string]bool{real: true}}
	for _, raw := range w.call.paths() {
		point := rulePoint{raw: filepath.Clean(raw)}
		point.path, _ = pathid.ResolveLenient(raw)
		if point.info, _ = os.Stat(raw); point.info == nil {
			point.info, _ = os.Stat(point.path)
		}
		w.files = w.files || point.info == nil || !point.info.IsDir()
		os.SameFile(point.info, point.info) // see folderIdentity
		w.points = append(w.points, point)
	}
	if checkout := w.call.checkout; checkout != "" {
		info, _ := os.Stat(checkout)
		w.points = append(w.points, rulePoint{raw: checkout, path: checkout, info: info})
		// A name in the checkout can be a file where the operator has a folder.
		w.files = w.files || w.call.operator(real) != real || w.checkoutBelow(real) != ""
	}
	w.nameRules()
	return w
}

// pathRules is how many paths the rules name.
func (w *WalkRules) pathRules() int {
	if w.call.checkout != "" {
		return len(w.points) - 1
	}
	return len(w.points)
}

// JudgesFiles reports whether a plain file can be decided otherwise than the
// folder that holds it for which file it is, not only for its name.
func (w *WalkRules) JudgesFiles() bool { return w != nil && w.files }

// ShowsPlain decides an entry that is no link, in a folder the walk shows.
// real is its real path. A file is known by its name alone when info is nil,
// or when no rule was about a file as the walk began.
func (w *WalkRules) ShowsPlain(real string, info fs.FileInfo) bool {
	if (info == nil || !info.IsDir() && !w.files) && !w.named(real) {
		return true
	}
	return !w.ruledAt(real, info) || w.decide(real, info)
}

// ShowsLink requires the target observed by the walk. A new lookup could
// find a different file; only the containing folders keep their decisions.
func (w *WalkRules) ShowsLink(real string, target fs.FileInfo) bool {
	if target == nil {
		slog.Debug("fs walk link not permitted", "module", "tools", "operation_id", w.call.operation, "action", w.call.action, "path", boundedTarget(real), "cause", "target_metadata_missing")
		return false
	}
	var passed []string
	shown := false
	for at := real; ; at = filepath.Dir(at) {
		seen := at == real
		if known, ok := w.shown[at]; ok && !seen {
			shown = known
			break
		}
		info := target
		if !seen {
			info, _ = os.Stat(at)
		}
		if filepath.Dir(at) == at || w.ruledAt(at, info) {
			if shown = w.decide(at, info); !seen {
				w.shown[at] = shown
			}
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

func (w *WalkRules) ruledAt(real string, info fs.FileInfo) bool {
	if !w.named(real) {
		return w.identified(real, info)
	}
	if !w.same(info) {
		w.byName++
	}
	return true
}

// decide asks the authority about real, where the walk saw info; nil when it
// did not look.
func (w *WalkRules) decide(real string, info fs.FileInfo) bool {
	w.evaluated++
	seen := seenAt{}
	seen.add(real, info)
	verdict := w.call.evaluateBy(seen.covers, nil, nil, real)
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
		"path", boundedTarget(real), "outcome", verdict.Outcome, "source", verdict.Source, "rule", verdict.RuleKey, "scope", verdict.Scope, "config_revision", verdict.Revision)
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
		"path_rules", w.pathRules(), "worker_checkout", boundedTarget(w.call.checkout), "rules", w.rules, "evaluations", w.evaluated, "asked_by_name_only", w.byName)
}
