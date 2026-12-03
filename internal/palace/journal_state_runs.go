package palace

// journal_state_runs.go - the index-run part of a state frame
// (journal_state_frames.go): what changed in each run, and its replay.
//
// A commit shares every run's Targets and Issues with its base until it
// writes them (engine_cow.go), so a run whose two maps are still base's
// changed only its fields, and its diff never reads a target. A commit that
// names the targets it changed (stateTouch.run, runTargets) is diffed over
// just those; the run's map sizes must then match, or the run is diffed whole.

import (
	"errors"
	"reflect"
	"sort"
)

func diffIndexRuns(base, candidate map[string]indexRun, touch stateTouch) []indexRunDelta {
	var out []indexRunDelta
	for id, run := range candidate {
		old, had := base[id]
		if !had {
			out = append(out, indexRunDelta{RunID: id, Whole: true, Run: run})
			continue
		}
		rd := indexRunDelta{RunID: id, Run: run}
		rd.Run.Targets, rd.Run.Issues = nil, nil
		switch {
		case sameMap(run.Targets, old.Targets) && sameMap(run.Issues, old.Issues):
			// Only the run's fields can differ.
		case id == touch.run && diffNamedTargets(&rd, old, run, touch.runTargets):
		default:
			diffAllTargets(&rd, old, run)
		}
		scalar := old
		scalar.Targets, scalar.Issues = nil, nil
		if len(rd.Targets)+len(rd.TargetsRemoved)+len(rd.Issues)+len(rd.IssuesRemoved) > 0 || !reflect.DeepEqual(scalar, rd.Run) {
			out = append(out, rd)
		}
	}
	for id := range base {
		if _, ok := candidate[id]; !ok {
			out = append(out, indexRunDelta{RunID: id, Removed: true})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RunID < out[j].RunID })
	return out
}

func diffAllTargets(rd *indexRunDelta, old, run indexRun) {
	for tid, target := range run.Targets {
		if prior, ok := old.Targets[tid]; !ok || prior != target {
			if rd.Targets == nil {
				rd.Targets = map[int64]indexTarget{}
			}
			rd.Targets[tid] = target
		}
	}
	for tid := range old.Targets {
		if _, ok := run.Targets[tid]; !ok {
			rd.TargetsRemoved = append(rd.TargetsRemoved, tid)
		}
	}
	for iid, issue := range run.Issues {
		if prior, ok := old.Issues[iid]; !ok || prior != issue {
			if rd.Issues == nil {
				rd.Issues = map[int64]indexIssue{}
			}
			rd.Issues[iid] = issue
		}
	}
	for iid := range old.Issues {
		if _, ok := run.Issues[iid]; !ok {
			rd.IssuesRemoved = append(rd.IssuesRemoved, iid)
		}
	}
}

// diffNamedTargets fills rd from the named targets and their issues only. It
// reports false, leaving rd unchanged, when those do not account for the
// change in either map's size (an unnamed target or issue was added or
// removed); the caller then diffs the run whole.
func diffNamedTargets(rd *indexRunDelta, old, run indexRun, ids []int64) bool {
	named := indexRunDelta{}
	grewTargets, grewIssues := 0, 0
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		target, now := run.Targets[id]
		prior, was := old.Targets[id]
		switch {
		case now && (!was || prior != target):
			if named.Targets == nil {
				named.Targets = map[int64]indexTarget{}
			}
			named.Targets[id] = target
		case !now && was:
			named.TargetsRemoved = append(named.TargetsRemoved, id)
		}
		grewTargets += presence(now) - presence(was)
		issue, now := run.Issues[id]
		priorIssue, was := old.Issues[id]
		switch {
		case now && (!was || priorIssue != issue):
			if named.Issues == nil {
				named.Issues = map[int64]indexIssue{}
			}
			named.Issues[id] = issue
		case !now && was:
			named.IssuesRemoved = append(named.IssuesRemoved, id)
		}
		grewIssues += presence(now) - presence(was)
	}
	if len(run.Targets)-len(old.Targets) != grewTargets || len(run.Issues)-len(old.Issues) != grewIssues {
		return false
	}
	rd.Targets, rd.TargetsRemoved, rd.Issues, rd.IssuesRemoved = named.Targets, named.TargetsRemoved, named.Issues, named.IssuesRemoved
	return true
}

func presence(ok bool) int {
	if ok {
		return 1
	}
	return 0
}

func applyIndexRunDelta(snap *snapshotData, rd indexRunDelta) error {
	if rd.RunID == "" {
		return errors.New("palace: state frame index run identity is invalid")
	}
	if rd.Removed {
		delete(snap.IndexRuns, rd.RunID)
		return nil
	}
	if rd.Whole {
		snap.IndexRuns[rd.RunID] = cloneIndexRun(rd.Run)
		return nil
	}
	old, ok := snap.IndexRuns[rd.RunID]
	if !ok {
		return errors.New("palace: state frame updates an absent index run")
	}
	next := rd.Run
	next.Targets, next.Issues = old.Targets, old.Issues
	if next.Targets == nil {
		next.Targets = map[int64]indexTarget{}
	}
	if next.Issues == nil {
		next.Issues = map[int64]indexIssue{}
	}
	for id, target := range rd.Targets {
		next.Targets[id] = target
	}
	for _, id := range rd.TargetsRemoved {
		delete(next.Targets, id)
	}
	for id, issue := range rd.Issues {
		next.Issues[id] = issue
	}
	for _, id := range rd.IssuesRemoved {
		delete(next.Issues, id)
	}
	snap.IndexRuns[rd.RunID] = next
	return nil
}
