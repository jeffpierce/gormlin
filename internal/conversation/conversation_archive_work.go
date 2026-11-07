package conversation

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// unfinishedWorkOf names the work this conversation started that is not finished, from the host's own
// state: command, child and goal jobs it owns that are still running or held, and child results that were
// captured but have not reached it yet. (Jobs runs are read from the DAG store, see refuseBusyOrStanding.)
// Archiving or deleting the conversation while any of it is in flight would deliver into a conversation the
// operator can no longer see.
func (s *Store) unfinishedWorkOf(ctx context.Context, id seam.OpaqueID) []string {
	var items []string
	if s.homes != nil && s.homes.Jobs != nil {
		jobs, err := s.homes.Jobs.List("")
		if err != nil {
			s.log.Warn("conversation: unfinished work could not list jobs", "module", "conversation", "conversation_id", id, "cause", err.Error(),
				"effect", "jobs the conversation owns are not named in an archive refusal")
		}
		for _, job := range jobs {
			if job.Owner.ConversationID != string(id) || (job.State != jobfiles.StateRunning && job.State != jobfiles.StateHeld) {
				continue
			}
			label := map[string]string{"command": "command job", "child": "child agent job", "goal": "goal job"}[job.Kind]
			if label == "" {
				continue
			}
			title := job.Title
			if title == "" {
				title = job.ID
			}
			items = append(items, fmt.Sprintf("the %s %q (%s)", label, title, job.State))
		}
	}
	if s.pendingJobResults != nil {
		ids, err := s.pendingJobResults(ctx, id)
		if err != nil {
			s.log.Warn("conversation: unfinished work could not read pending job results", "module", "conversation", "conversation_id", id, "cause", err.Error(),
				"effect", "job results still on their way are not named in an archive refusal")
		}
		for _, jobID := range ids {
			title := jobID
			if job, readErr := s.homes.Jobs.Read(jobID); readErr == nil && job.Title != "" {
				title = job.Title
			}
			items = append(items, fmt.Sprintf("the job %q, whose result has not been delivered to it yet", title))
		}
	}
	cases, err := s.ClassifyChildrenAtRestart(ctx)
	if err != nil {
		s.log.Warn("conversation: unfinished work could not classify child results", "module", "conversation", "conversation_id", id, "cause", err.Error(),
			"effect", "child results still on their way are not named in an archive refusal")
	}
	seen := map[seam.OpaqueID]bool{}
	for _, c := range cases {
		if c.Case != RestartRepublish || c.Admission.Producer.ConversationID != id || seen[c.Admission.WorkOriginID] {
			continue
		}
		seen[c.Admission.WorkOriginID] = true
		title := string(c.Admission.WorkOriginID)
		if job, readErr := s.homes.Jobs.Read(string(c.Admission.WorkOriginID)); readErr == nil && job.Title != "" {
			title = job.Title
		}
		items = append(items, fmt.Sprintf("the child agent job %q, whose result has not reached it yet", title))
	}
	return items
}

// unfinishedWorkRefusal is the refusal text for a non-empty unfinishedWorkOf.
func unfinishedWorkRefusal(items []string, action string) string {
	named := strings.Join(items[:min(len(items), 2)], " and ")
	if len(items) > 2 {
		named += fmt.Sprintf(" (and %d more)", len(items)-2)
	}
	return fmt.Sprintf("This conversation started %s, which has not finished, so it cannot be %s. Stop it or let it finish first.", named, action)
}
