package goals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// tagShape is the one call shape of a goal tag, as the jobs family names it.
const tagShape = `{"action":"goal_tag","goal_id":"<goal id>","job_id":"<job_id of a running command job or run_id of a running Jobs run>"}`

// tagFields are what a tag reads. goal_revision is accepted as the observed
// revision every other goal mutation carries; the tag does not depend on it.
var tagFields = map[string]bool{"action": true, "goal_id": true, "job_id": true, "goal_revision": true}

// tagJob adds one running job to an exact goal. A call of any other shape is
// refused with the one shape that works.
func tagJob(ctx context.Context, exec tools.ExecutionContext, call tools.ToolCall, principal seam.OpaqueID, p params) (any, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(call.Arguments, &fields); err != nil {
		return nil, fmt.Errorf("goal tag arguments must be an object; send %s", tagShape)
	}
	var extra []string
	for name := range fields {
		if !tagFields[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	switch {
	case len(extra) > 0:
		return nil, fmt.Errorf("goal tag does not take %v; send exactly %s", extra, tagShape)
	case p.GoalID == "" || p.JobID == "":
		return nil, fmt.Errorf("goal tag needs both goal_id and job_id; send exactly %s", tagShape)
	}
	tagger, ok := exec.GoalAuthority.(seam.GoalJobTagger)
	if !ok {
		return nil, errors.New("goal job tagging is unavailable in this host")
	}
	return tagger.TagGoalJob(ctx, seam.GoalJobTag{GoalID: p.GoalID, JobID: p.JobID, PrincipalID: principal, StandingAgentID: exec.StandingAgentID,
		OperationID: exec.OperationID, ToolCallID: seam.OpaqueID(call.ID), ObservedRevision: p.Revision})
}
