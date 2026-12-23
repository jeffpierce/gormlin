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
// only the link goes, so it is judged by its own place and not by where it leads.
type insideRules struct {
	*WalkRules
	info os.FileInfo // the folder
	to   string      // where a move puts it; empty for a delete
	// links are the rule paths that are links themselves. A point is the place
	// a rule path leads to.
	links []os.FileInfo
	own   []string // the rule paths with only their last name not followed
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

// CheckInside refuses to delete the folder at path, or to move it to the path
// to, when the operator's rules do not allow this agent to do that with
// something inside it. info is the folder the call holds. It never asks.
func CheckInside(ctx context.Context, path string, info os.FileInfo, to string) error {
	rules := NewWalkRules(ctx, path, "")
	if rules == nil {
		return nil
	}
	w := &insideRules{WalkRules: rules, info: info}
	if to != "" {
		w.to = filepath.Join(scopePath(filepath.Dir(to), nil), filepath.Base(to))
	}
	w.look()
	nothing := "Nothing was deleted."
	if rules.call.action == "move" {
		nothing = "Nothing was moved."
	}
	attrs := []any{"module", "tools", "operation_id", rules.call.operation, "action", rules.call.action, "folder", boundedTarget(w.root),
		"path_rules", w.pathRules(), "worker_checkout", boundedTarget(w.call.checkout)}
	at, verdict, err := w.refused(ctx)
	attrs = append(attrs, "every_entry", w.walks, "evaluations", w.evaluated)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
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
	for _, point := range w.points {
		folder, _ := pathid.ResolveLenient(filepath.Dir(point.raw))
		w.own = append(w.own, filepath.Join(folder, filepath.Base(point.raw)))
		if info, err := os.Lstat(point.raw); err == nil && leadsElsewhere(info) {
			w.links = append(w.links, info)
		}
		if point.info != nil && !point.info.IsDir() && !w.walks {
			names, err := pathid.Names(point.path)
			w.walks = err != nil || names > 1
		}
	}
}

// refused is the first entry the rules do not allow, empty for none.
func (w *insideRules) refused(ctx context.Context) (string, toolperm.Verdict, error) {
	if now, err := os.Stat(w.root); err != nil || !os.SameFile(now, w.info) {
		return "", toolperm.Verdict{}, errors.Join(errors.New("another folder is at this path now"), err)
	}
	if !w.walks {
		for _, rel := range w.ruled() {
			if verdict := w.judge(rel); !w.call.allows(verdict) {
				return filepath.Join(w.root, rel), verdict, nil
			}
		}
		return "", toolperm.Verdict{}, ctx.Err()
	}
	var at string
	var refused toolperm.Verdict
	err := filepath.WalkDir(w.root, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, fs.ErrNotExist) || err == nil && path == w.root {
			return nil
		}
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(w.root, path)
		if err != nil || !w.named(rel, info) {
			return err
		}
		if verdict := w.judge(rel); !w.call.allows(verdict) {
			at, refused = path, verdict
			return filepath.SkipAll
		}
		return nil
	})
	return at, refused, err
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
	return w.call.evaluate(w.places(rel)...)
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
		if w.to != "" { // nothing is there yet, so these are compared by spelling
			for _, path := range []string{point.raw, point.path} {
				if rel, inside := strings.CutPrefix(path, w.to+string(filepath.Separator)); inside {
					add(rel)
				}
			}
		}
	}
	return rels
}

// holds reports an entry of the folder itself, not one behind a link in it.
func (w *insideRules) holds(rel string) bool {
	at := w.root
	names := strings.Split(rel, string(filepath.Separator))
	for i, name := range names {
		at = filepath.Join(at, name)
		info, err := os.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) || err == nil && i < len(names)-1 && !info.IsDir() {
			return false
		}
	}
	return true
}

// named reports whether a rule can be about an entry the walk met.
func (w *insideRules) named(rel string, info fs.FileInfo) bool {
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
