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
func (s *Store) unfinishedWorkOf(ctx context.Context, lineage []seam.OpaqueID) ([]string, error) {
	var items []string
	owners := make(map[seam.OpaqueID]bool, len(lineage))
	for _, id := range lineage {
		owners[id] = true
	}
	f := s.flight()
	f.mu.Lock()
	for _, pending := range f.inboxSubmissions {
		if owners[pending.item.ConversationID] {
			items = append(items, "a message whose saved state is being checked")
			break
		}
	}
	for _, record := range f.inbox {
		if owners[record.item.ConversationID] && (record.start != nil || record.item.State == "pending" || record.item.State == "preparing") {
			items = append(items, "a queued message or result awaiting delivery")
			break
		}
	}
	f.mu.Unlock()
	for _, id := range lineage {
		unclaimed, err := s.archiveUnclaimedInbox(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("check retained inbox for %s: %w", id, err)
		}
		if unclaimed {
			items = append(items, "a retained message or result awaiting resolution")
		}
	}
	if s.homes == nil || s.homes.Jobs == nil {
		return nil, fmt.Errorf("job ownership is unavailable")
	}
	jobs, err := s.homes.Jobs.ListRetainedStrict("")
	if err != nil {
		return nil, fmt.Errorf("check unfinished jobs: %w", err)
	}
	for _, job := range jobs {
		if !owners[seam.OpaqueID(job.Owner.ConversationID)] {
			continue
		}
		switch job.State {
		case jobfiles.StateRunning, jobfiles.StateHeld, jobfiles.StateDone, jobfiles.StateFailed, jobfiles.StateCancelled, jobfiles.StateInterrupted:
		default:
			return nil, fmt.Errorf("job %s has unknown retained state %q", job.ID, job.State)
		}
		if job.State != jobfiles.StateRunning && job.State != jobfiles.StateHeld {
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
	if s.pendingJobResults == nil {
		return nil, fmt.Errorf("durable job result reader is unavailable")
	}
	for _, id := range lineage {
		ids, err := s.pendingJobResults(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("check undelivered job results for %s: %w", id, err)
		}
		for _, jobID := range ids {
			title := jobID
			if job, _, readErr := s.homes.Jobs.ReadRetained(jobID); readErr == nil && job.Title != "" {
				title = job.Title
			}
			items = append(items, fmt.Sprintf("the job %q, whose result has not been delivered to it yet", title))
		}
	}
	children, err := s.archiveChildWork(ctx, jobs, lineage)
	if err != nil {
		return nil, fmt.Errorf("check retained child results: %w", err)
	}
	return append(items, children...), nil
}

// unfinishedWorkRefusal is the refusal text for a non-empty unfinishedWorkOf.
func unfinishedWorkRefusal(items []string, action string) string {
	named := strings.Join(items[:min(len(items), 2)], " and ")
	if len(items) > 2 {
		named += fmt.Sprintf(" (and %d more)", len(items)-2)
	}
	return fmt.Sprintf("This conversation started %s, which has not finished, so it cannot be %s. Stop it or let it finish first.", named, action)
}
