package goals

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// GoalChildAttributionRecoveryPage lists linked child work origins in origin
// order together with what this process still knows of their parent operation.
func (s *Store) GoalChildAttributionRecoveryPage(ctx context.Context, cursor string, limit int) (seam.GoalChildAttributionPage, error) {
	var out seam.GoalChildAttributionPage
	if limit < 0 || limit > 100 {
		return out, fmt.Errorf("goals: attribution recovery page bounds are invalid")
	}
	if limit == 0 {
		limit = 25
	}
	goals, err := s.all()
	if err != nil {
		return out, err
	}
	type linked struct {
		g *goal
		c childRecord
	}
	var children []linked
	for _, g := range goals {
		settled := settledAttributions(g)
		for _, c := range g.body.Children {
			// A command job runs no model and has no usage to attribute.
			if c.Kind != childKindJob && string(c.WorkOriginID) > cursor && !settled[c.WorkOriginID] {
				children = append(children, linked{g, c})
			}
		}
	}
	sort.Slice(children, func(i, j int) bool { return children[i].c.WorkOriginID < children[j].c.WorkOriginID })
	// Only this page's children get a candidate built: every page used to build one for every child after the
	// cursor and then cut the list, so recovery of N children did N*N/limit snapshot checks.
	if len(children) > limit {
		children = children[:limit]
		out.NextCursor = string(children[limit-1].c.WorkOriginID)
	}
	for _, item := range children {
		g, child := item.g, item.c
		c := seam.GoalChildAttributionCandidate{GoalID: g.id(), GoalRevision: child.GoalRevision, PrincipalID: g.body.PrincipalID,
			StandingAgentID: g.body.StandingAgentID, WorkOriginID: child.WorkOriginID, ParentOperationID: child.ParentOperationID}
		// The parent operation may have run in an earlier process; its
		// snapshot is then rebuilt from the goal file's link (durable_link.go).
		parent, rebuilt, found, err := s.parentSnapshotOf(g, child)
		if err != nil {
			return out, err
		}
		c.ParentSnapshotFound = found
		if found && rebuilt {
			c.ParentSnapshotValid = true
		} else if found {
			c.ParentWorkOriginID, c.ParentWorkRole = parent.WorkOriginID, parent.WorkRole
			revision, hasRevision := g.specAt(child.GoalRevision)
			c.ParentSnapshotValid = parent.GoalID == c.GoalID && parent.GoalRevision == c.GoalRevision && c.GoalRevision > 0 &&
				parent.StandingAgentID == c.StandingAgentID &&
				(parent.WorkRole == "primary" || parent.WorkRole == "delegated") &&
				(parent.WorkRole != "delegated" || parent.WorkOriginID != "") && hasRevision && equalGoalSpecJSON(mustJSON(parent.Spec), mustJSON(revision.Spec))
		}
		out.Candidates = append(out.Candidates, c)
	}
	if out.Candidates == nil {
		out.Candidates = []seam.GoalChildAttributionCandidate{}
	}
	return out, nil
}

func equalGoalSpecJSON(left, right string) bool {
	var a, b seam.GoalSpec
	if json.Unmarshal([]byte(left), &a) != nil || json.Unmarshal([]byte(right), &b) != nil {
		return false
	}
	canonicalA, errA := json.Marshal(a)
	canonicalB, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(canonicalA) == string(canonicalB)
}

var _ seam.GoalChildAttributionRecovery = (*Store)(nil)
