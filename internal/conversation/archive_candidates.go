package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// StorageSweepActor is the name an archive made by the storage sweep carries in its log lines ("by").
const StorageSweepActor = "storage sweep"

// ArchiveCandidate is one active conversation as the storage sweep sees it: when its transcript was last
// appended to, how large it is, and each reason it must not be archived. A conversation with every flag
// false is idle and may be archived.
type ArchiveCandidate struct {
	ConversationID seam.OpaqueID
	// LastAppend is the modification time of the transcript file, which every append moves.
	LastAppend time.Time
	// Bytes is the size of the transcript file.
	Bytes int64
	// OpenInTab: the saved window has it as a tab or the active one, a surface is attached to it, or it
	// is the selected conversation.
	OpenInTab bool
	// Running: a reply is in flight for it or its work lineage, a context rollover is settling, or its
	// child creation is still being written.
	Running bool
	// LiveWorker: it is the conversation of a child that has not finished, or it owns a command still
	// running.
	LiveWorker bool
	// QueuedInbox: a message is queued for it or being delivered.
	QueuedInbox bool
	// ActiveGoal: it owns a goal that is not stopped or completed.
	ActiveGoal bool
	// RunningChildOrDAG: it owns a child or a Jobs run that has not finished (running or held).
	RunningChildOrDAG bool
	// OpenHold: a policy hold it opened is still waiting for an answer.
	OpenHold bool
	// AgentMain: it is the conversation a standing agent currently works in (its Main); archiving it
	// would start a new Main for the agent.
	AgentMain bool
	// AppendedRecently: its transcript was appended to after the idle cutoff the sweep asked for (set by the
	// check made under the archive locks; the listing only returns conversations that are idle by construction).
	AppendedRecently bool
	// Unverified: its transcript summary could not be read or made, so its open holds are unknown and it
	// is left alone.
	Unverified bool
	// CheckErr is why this one conversation could not be checked; the rest of the list is still good.
	CheckErr error
}

// BusyReasons names every true flag, in a fixed order; empty means the conversation is idle.
func (c ArchiveCandidate) BusyReasons() []string {
	var out []string
	for _, r := range []struct {
		on   bool
		name string
	}{{c.OpenInTab, "open_in_tab"}, {c.Running, "running"}, {c.LiveWorker, "live_worker"}, {c.QueuedInbox, "queued_inbox"},
		{c.ActiveGoal, "active_goal"}, {c.RunningChildOrDAG, "running_child_or_dag"}, {c.OpenHold, "open_hold"}, {c.AgentMain, "agent_main"},
		{c.AppendedRecently, "appended_recently"}, {c.Unverified, "unverified"}} {
		if r.on {
			out = append(out, r.name)
		}
	}
	return out
}

// ArchiveBusyError is why ArchiveForStorageSweep archived nothing: the conversation is in use. Nothing was
// changed; the sweep tries it again next pass.
type ArchiveBusyError struct {
	ConversationID seam.OpaqueID
	Reasons        []string
}

func (e *ArchiveBusyError) Error() string {
	return fmt.Sprintf("conversation %s is in use (%s); it is not archived", e.ConversationID, strings.Join(e.Reasons, ", "))
}

// StorageArchiveResult is what an archive by the storage sweep stored.
type StorageArchiveResult struct {
	OriginalBytes   int64
	CompressedBytes int64
}

// unfinishedWork indexes the jobs that have not finished by the conversation they belong to.
type unfinishedWork struct {
	command, dag, goal, child map[string]bool // owner conversation ids
	childConversation         map[string]bool // conversations that are a running child's own
}

func (s *Store) unfinishedWork() (unfinishedWork, error) {
	out := unfinishedWork{command: map[string]bool{}, dag: map[string]bool{}, goal: map[string]bool{}, child: map[string]bool{}, childConversation: map[string]bool{}}
	for _, kind := range []struct {
		name string
		into map[string]bool
	}{{"command", out.command}, {jobfiles.TrackedDAGKind, out.dag}, {"goal", out.goal}, {jobfiles.TrackedChildKind, out.child}} {
		jobs, err := s.homes.Jobs.ListUnfinished(kind.name)
		if err != nil {
			return out, fmt.Errorf("list unfinished %s jobs: %w", kind.name, err)
		}
		for _, job := range jobs {
			if job.Owner.ConversationID != "" {
				kind.into[job.Owner.ConversationID] = true
			}
			if kind.name != jobfiles.TrackedChildKind {
				continue
			}
			if len(job.Body) == 0 {
				if job, err = s.homes.Jobs.Read(job.ID); err != nil {
					return out, fmt.Errorf("read child job %s: %w", job.ID, err)
				}
			}
			var rec childOriginRecord
			if err = json.Unmarshal(job.Body, &rec); err == nil && rec.Admission.Child.ConversationID != "" {
				out.childConversation[string(rec.Admission.Child.ConversationID)] = true
			}
		}
	}
	return out, nil
}

// rolloverLineage is id followed by the predecessors committed rollover links lead back to.
func rolloverLineage(id seam.OpaqueID) []seam.OpaqueID {
	out := []seam.OpaqueID{id}
	seen := map[seam.OpaqueID]bool{id: true}
	for current := id; ; {
		link, found := committedRolloverInto(current)
		if !found || seen[link.Predecessor.ConversationID] {
			return out
		}
		current = link.Predecessor.ConversationID
		seen[current] = true
		out = append(out, current)
	}
}

// openConversations are the conversations the window shows or a surface is attached to right now.
func openConversations() (map[string]bool, error) {
	open := map[string]bool{}
	hub.mu.Lock()
	entry, found, err := hub.windowLocked()
	hub.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if found {
		for _, tab := range entry.Tabs {
			open[tab] = true
		}
		if entry.Active != nil {
			open[*entry.Active] = true
		}
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	for _, a := range live.attachments {
		if !a.Closed {
			open[string(a.ConversationID)] = true
		}
	}
	for _, sel := range live.selections {
		if sel.ConversationID != nil {
			open[string(*sel.ConversationID)] = true
		}
	}
	return open, nil
}

// archiveCandidate fills the flags of one conversation. sum may be nil (its transcript summary is not known).
func (s *Store) archiveCandidate(ctx context.Context, c ArchiveCandidate, sum *transcriptSummary, open map[string]bool, work unfinishedWork) (ArchiveCandidate, error) {
	id := c.ConversationID
	c.OpenInTab = open[string(id)]
	lineage := rolloverLineage(id)
	cause, err := s.lineageWriting(ctx, id, lineage)
	if err != nil {
		return c, err
	}
	switch cause {
	case "":
	case "message_being_queued", "queued_message_delivering":
		c.QueuedInbox = true
	default:
		c.Running = true
	}
	if sum != nil {
		c.OpenHold = len(sum.OpenHolds) > 0
	}
	c.Unverified = sum == nil || sum.Unreadable != "" // no summary means the holds are unknown, not empty
	// The inbox queue log's open items are put back in memory once per process
	// (RestoreDurableInbox); after that the inbox in memory is the whole queue.
	// Until the log has been read (RestoreDurableInbox logged why) it may hold
	// messages for this conversation, so it counts as queued.
	if err := s.RestoreDurableInbox(ctx); err != nil {
		c.QueuedInbox = true
	}
	f := s.flight()
	f.mu.Lock()
	for _, record := range f.inbox {
		if state := record.item.State; (state == seam.InboxStatePending || state == seam.InboxStatePreparing) && record.item.ConversationID == id {
			c.QueuedInbox = true
		}
	}
	f.mu.Unlock()
	c.LiveWorker = work.childConversation[string(id)]
	for _, owner := range lineage {
		c.LiveWorker = c.LiveWorker || work.command[string(owner)]
		c.ActiveGoal = c.ActiveGoal || work.goal[string(owner)]
		c.RunningChildOrDAG = c.RunningChildOrDAG || work.child[string(owner)] || work.dag[string(owner)]
	}
	agents, err := hub.agentsRoutedTo(id)
	if err != nil {
		return c, fmt.Errorf("read agent routes: %w", err)
	}
	c.AgentMain = len(agents) > 0
	return c, nil
}
