package goals

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TagGoalChildJob adds a running command job to an active goal by a tag. The
// association is the child record the goal already keeps for a command job its
// own work started, so the job is outstanding goal work exactly like one: the
// boundary waits for it, its end wakes a parked goal, and Stop cancels it. A
// tagged record has no parent operation; TagOperationID names the tool call
// operation that added it. added is false when the job already was this
// goal's child. A job of another goal, or a goal that is not active, is
// refused with that cause.
func (s *Store) TagGoalChildJob(ctx context.Context, goalID seam.OpaqueID, job seam.JobTarget, operation seam.OpaqueID) (uint64, bool, error) {
	if goalID == "" || job.JobID == "" || job.JobAttemptID == "" || operation == "" {
		return 0, false, fmt.Errorf("goals: exact goal, command job and tagging operation required")
	}
	finish, err := s.beginCommandJobLink(ctx, job)
	if err != nil {
		return 0, false, err
	}
	defer finish()
	s.mu.Lock()
	defer s.mu.Unlock()
	goals, err := s.all()
	if err != nil {
		return 0, false, err
	}
	if owner, _ := findChild(goals, job.JobID); owner != nil && owner.id() != goalID {
		return 0, false, refuse(seam.CodeJobConflict, "goals: command job %s already belongs to goal %s; a job belongs to one goal", job.JobID, owner.id())
	}
	g, err := s.load(goalID)
	if err != nil {
		return 0, false, err
	}
	revision := g.revision()
	added, err := s.linkChildRecord(goalID, childRecord{WorkOriginID: job.JobID, Kind: childKindJob, JobAttemptID: job.JobAttemptID,
		GoalRevision: revision, TagOperationID: operation})
	return revision, added, err
}

// ChildJobRuns lists a goal's command job children for its view, adopted and
// tagged, each named by its job file's title (the command line it ran). A job
// whose file is no longer listed keeps an empty title.
func (s *Store) ChildJobRuns(ctx context.Context, goalID seam.OpaqueID) ([]seam.GoalRunRef, error) {
	g, err := s.loadShared(goalID)
	if err != nil {
		return nil, err
	}
	out := []seam.GoalRunRef{}
	var titles map[string]string
	for _, c := range g.body.Children {
		if c.Kind != childKindJob {
			continue
		}
		if titles == nil {
			titles = s.commandJobTitles()
		}
		out = append(out, seam.GoalRunRef{RunID: c.WorkOriginID, Title: titles[string(c.WorkOriginID)], State: childJobViewState(c.State),
			CreatedAt: c.LinkedAt, Kind: seam.GoalJobKindCommand, Tagged: c.TagOperationID != ""})
	}
	return out, nil
}

func (s *Store) commandJobTitles() map[string]string {
	out := map[string]string{}
	jobs, err := s.jobs()
	if err != nil {
		return out
	}
	list, err := jobs.List(seam.GoalJobKindCommand)
	if err != nil {
		s.logEvent("goal command job titles not read", "cause", err.Error(), "effect", "the goal's command jobs are listed by id")
		return out
	}
	for _, job := range list {
		out[job.ID] = job.Title
	}
	return out
}

// childJobViewState words a child record's state the way a Jobs run's is.
func childJobViewState(state string) string {
	switch state {
	case "outstanding":
		return "running"
	case "canceled":
		return "cancelled"
	}
	return state
}

// ActiveGoalChoices lists the principal's active goals, newest first, for the
// operator's add-to-goal picker.
func (s *Store) ActiveGoalChoices(ctx context.Context, principal seam.OpaqueID) ([]seam.JobGoalChoice, error) {
	goals, err := s.all()
	if err != nil {
		return nil, err
	}
	out := []seam.JobGoalChoice{}
	for _, g := range goals {
		if g.body.PrincipalID == principal && g.body.State == seam.GoalActive {
			out = append(out, seam.JobGoalChoice{GoalID: g.id(), StandingAgentID: g.body.StandingAgentID, Objective: g.body.Spec.Objective, Revision: g.revision()})
		}
	}
	created := map[seam.OpaqueID]time.Time{}
	for _, g := range goals {
		created[g.id()] = g.job.CreatedAt
	}
	sort.Slice(out, func(i, j int) bool { return created[out[i].GoalID].After(created[out[j].GoalID]) })
	return out, nil
}
