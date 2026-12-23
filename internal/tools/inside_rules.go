package tools

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// insideRules decides what a recursive delete or the move of a folder takes
// along. Every entry is decided as a direct call on it would be, except a link:
// only the link goes, so it is judged by its own place and not by where it leads,
// and by what a rule protects through it. A move needs the rules on reading to
// allow every other entry too.
type insideRules struct {
	*WalkRules
	insideFolder
	to string // where a move puts it; empty for a delete
	// links are the rule paths that are links themselves, nil for any other. A
	// point is the place a rule path leads to.
	links []os.FileInfo
	own   []string  // the rule paths with only their last name not followed
	ways  []ruleWay // how the rules get to what they protect
	walks bool
}

// InsideRefusal is a delete or move of a folder that was refused as a whole
// before it changed anything.
type InsideRefusal struct{ message, cause string }

func (e *InsideRefusal) Error() string { return CodeToolPermissionDenied + ": " + e.message }

func (e *InsideRefusal) ToolFailureEvidence() *Failure {
	return &Failure{Kind: FailureRefused, Cause: seam.Cause{Code: seam.Code(CodeToolPermissionDenied),
		Source: "internal/tools", Type: e.cause, Detail: e.Error()}}
}

// ErrInsideReplaced is another folder in the place of the one to look into, for
// a call with no read boundary. The caller words it and logs it.
var ErrInsideReplaced = errors.New("another folder is at this path now")

// CheckInside refuses to delete the folder name of dir, or to move it to the
// path to, when the operator's rules do not allow this agent to do that with
// something inside it. info is the folder the call holds, and that folder is
// looked into, through dir. Without a dir, for a rule made after the folder was
// opened by its path, it is opened by path. It never asks.
func CheckInside(ctx context.Context, dir *DirHandle, name, path string, info os.FileInfo, to string) error {
	if call := walkCallFrom(ctx); call == nil || !call.ruledByPath() {
		return nil // a rule about no path decides the same for everything inside
	}
	held, opened := dir != nil, error(nil)
	if !held {
		if dir, opened = openNow(filepath.Dir(path)); opened != nil {
			dir = &DirHandle{verdict: ReadVerdict{Path: scopePath(filepath.Dir(path), nil)}}
		} else {
			defer dir.Close()
		}
		if to != "" {
			to = filepath.Join(scopePath(filepath.Dir(to), nil), filepath.Base(to))
		}
	}
	rules := NewWalkRules(ctx, path, filepath.Join(dir.verdict.Path, name))
	if rules == nil {
		return nil
	}
	w := &insideRules{WalkRules: rules, to: to, insideFolder: insideFolder{dir: dir, name: name, info: info}}
	defer w.close()
	w.look()
	nothing := "Nothing was deleted."
	if rules.call.action == "move" {
		nothing = "Nothing was moved."
	}
	attrs := []any{"module", "tools", "operation_id", rules.call.operation, "action", rules.call.action, "folder", boundedTarget(w.root),
		"path_rules", w.pathRules(), "worker_checkout", boundedTarget(w.call.checkout)}
	at, verdict, err := "", toolperm.Verdict{}, opened
	if err == nil {
		at, verdict, err = w.refused(ctx)
	}
	attrs = append(attrs, "every_entry", w.walks, "evaluations", w.evaluated)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if held && dir.boundary == nil && errors.Is(err, ErrInsideReplaced) {
			return ErrInsideReplaced
		}
		slog.WarnContext(ctx, "fs folder not checked against the operator's permission rules", append(attrs, "receipt", true,
			"decision", "refused", "cause", err, "effect", nothing)...)
		return &InsideRefusal{cause: "folder_rules_unchecked",
			message: "Not everything inside this folder could be checked against the operator's permission rules. " + nothing}
	}
	if at == "" {
		slog.DebugContext(ctx, "fs folder allowed by the operator's permission rules", attrs...)
		return nil
	}
	unit := diag.UnitFrom(ctx)
	unit.Set("permission_decision", string(verdict.Outcome)+"_inside_folder")
	unit.Set("permission_rule", verdict.RuleKey)
	unit.Set("permission_decided_scope", verdict.Scope)
	slog.InfoContext(ctx, "fs folder refused: a permission rule protects something inside it", append(attrs, "receipt", true,
		"decision", "refused", "path", boundedTarget(at), "outcome", verdict.Outcome, "source", verdict.Source, "rule", verdict.RuleKey,
		"scope", verdict.Scope, "config_revision", verdict.Revision, "effect", nothing)...)
	return &InsideRefusal{cause: "permission_rule_inside_folder",
		message: "The operator's permission rules protect something inside this folder. " + nothing}
}

// look finds out where the rules can hold in the folder. That is at the rule
// paths themselves, unless a rule is about a file with more names (hard links),
// which can be anywhere, or a worker's checkout stands for the operator's
// project, whose links are not the checkout's. Then every entry is looked at,
// also when the checkout is only a part of the folder, or of where it goes.
func (w *insideRules) look() {
	w.walks = w.call.operator(w.root) != w.root || w.checkoutBelow(w.root) != "" ||
		w.to != "" && w.call.checkout != "" && (w.call.operator(w.to) != w.to || pathid.Within(w.call.checkout, w.to))
	w.above = foldersAbove(w.dir.verdict.Path)
	w.ways = w.call.ruleWays()
	for _, point := range w.points {
		folder, _ := pathid.ResolveLenient(filepath.Dir(point.raw))
		w.own = append(w.own, filepath.Join(folder, filepath.Base(point.raw)))
		link, err := os.Lstat(point.raw)
		if err != nil || !leadsElsewhere(link) {
			link = nil
		}
		w.links = append(w.links, link)
		if point.info != nil && !point.info.IsDir() && !w.walks {
			names, err := pathid.Names(point.path)
			w.walks = err != nil || names > 1
		}
	}
}

// refused is the first entry the rules do not allow, empty for none. The rules
// were looked up by their paths, so the folder must be at its own before and
// after.
func (w *insideRules) refused(ctx context.Context) (at string, verdict toolperm.Verdict, err error) {
	if !w.still() {
		return "", verdict, ErrInsideReplaced
	}
	judge := func(rel string) bool {
		if verdict = w.judge(rel); !w.call.allows(verdict) {
			at = filepath.Join(w.root, rel)
		}
		return at == ""
	}
	if w.walks {
		var folder *os.Root
		if folder, err = w.folder(); err == nil {
			_, err = eachEntry(ctx, folder, "", func(rel string, info fs.FileInfo) bool { return !w.named(rel, info) || judge(rel) })
		}
	} else {
		for _, rel := range w.ruled() {
			if !judge(rel) {
				break
			}
		}
		err = ctx.Err()
	}
	if err == nil && at == "" && !w.still() {
		err = ErrInsideReplaced
	}
	return at, verdict, err
}

// places are the paths a direct call on the entry would have.
func (w *insideRules) places(rel string) []string {
	places := []string{filepath.Join(w.root, rel)}
	if w.to != "" {
		places = append(places, filepath.Join(w.to, rel))
	}
	return places
}

func (w *insideRules) judge(rel string) toolperm.Verdict {
	w.evaluated++
	paths, held, info := w.places(rel), []toolperm.HeldPath(nil), os.FileInfo(nil)
	if chain, _ := w.entries(rel); len(chain) == strings.Count(rel, string(filepath.Separator))+1 {
		info = chain[len(chain)-1]
		held = w.call.protectedThrough(w.ways, paths[0], info)
	}
	var reads []string
	if w.to != "" && !onlyLink(paths[0], info) {
		reads = []string{"path:" + paths[0]}
	}
	return w.call.evaluateBy(w.covers, held, reads, paths...)
}

// ruled are the entries of the folder a rule names, relative to it.
func (w *insideRules) ruled() []string {
	var rels []string
	add := func(rel string) {
		if rel != "" && !slices.Contains(rels, rel) && w.holds(rel) {
			rels = append(rels, rel)
		}
	}
	for i, point := range w.points {
		add(pathBelow(w.info, point.path))
		add(pathBelow(w.info, w.own[i]))
		for _, path := range []string{point.raw, point.path, w.own[i]} {
			add(spelledBelow(w.root, path))
		}
		if w.to != "" { // nothing is there yet, so these are compared by spelling
			for _, path := range []string{point.raw, point.path} {
				if rel, inside := strings.CutPrefix(path, w.to+string(filepath.Separator)); inside {
					add(rel)
				}
			}
		}
	}
	for _, way := range w.ways {
		for _, link := range way.links {
			add(pathBelow(w.info, link.Path))
		}
	}
	return rels
}

// named reports whether a rule can be about an entry the walk met.
func (w *insideRules) named(rel string, info fs.FileInfo) bool {
	if len(w.call.protectedThrough(w.ways, filepath.Join(w.root, rel), info)) > 0 {
		return true
	}
	look := os.Stat
	if leadsElsewhere(info) {
		look = os.Lstat
	}
	for i, at := range w.places(rel) {
		if i > 0 {
			info = nil // not there yet
		}
		if w.namedEntry(at, info) {
			return true
		}
		if seen := w.call.operator(at); seen != at {
			there, _ := look(seen)
			if w.namedEntry(seen, there) {
				return true
			}
		}
	}
	return false
}

// namedEntry goes by the path as well as by what was there when the rules were
// looked at: another program can have put a new file in its place since.
func (w *insideRules) namedEntry(path string, info fs.FileInfo) bool {
	_, byName := w.names[foldPath(path)]
	return byName || w.same(info) || info != nil && slices.ContainsFunc(w.links, func(link os.FileInfo) bool { return os.SameFile(info, link) })
}
