package conversation

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestArchiveCandidatesExcludeEveryBusyCase(t *testing.T) {
	cases := map[string]struct {
		make func(t *testing.T, s *Store, c seam.ConversationCoordinate) (undo func())
		flag func(ArchiveCandidate) bool
	}{
		"open_in_tab": {func(t *testing.T, s *Store, c seam.ConversationCoordinate) func() {
			hub.mu.Lock()
			defer hub.mu.Unlock()
			if err := hub.writeWindowLocked(windowEntry{WindowID: "w", Tabs: []string{string(c.ConversationID)}}); err != nil {
				t.Fatal(err)
			}
			return func() {}
		}, func(c ArchiveCandidate) bool { return c.OpenInTab }},
		"running": {func(t *testing.T, s *Store, c seam.ConversationCoordinate) func() {
			op := string(seam.NewOpaqueID())
			if err := admitDispatchIntent(dispatchIntent{OperationID: op, ConversationID: string(c.ConversationID), State: "accepted", Active: true, AcceptedAt: time.Now().UTC()}); err != nil {
				t.Fatal(err)
			}
			return func() { journal.mu.Lock(); delete(journal.intents, op); journal.mu.Unlock() }
		}, func(c ArchiveCandidate) bool { return c.Running }},
		"queued_inbox": {func(t *testing.T, s *Store, c seam.ConversationCoordinate) func() {
			f := s.flight()
			f.mu.Lock()
			f.inbox["q1"] = &inboxRecord{item: seam.InboxItem{ItemID: "q1", ConversationID: c.ConversationID, State: seam.InboxStatePending}}
			f.mu.Unlock()
			return func() {}
		}, func(c ArchiveCandidate) bool { return c.QueuedInbox }},
		"active_goal":         {jobCase("goal", "running"), func(c ArchiveCandidate) bool { return c.ActiveGoal }},
		"held_goal":           {jobCase("goal", "held"), func(c ArchiveCandidate) bool { return c.ActiveGoal }},
		"running_child":       {jobCase("child", "running"), func(c ArchiveCandidate) bool { return c.RunningChildOrDAG }},
		"running_dag":         {jobCase("dag", "running"), func(c ArchiveCandidate) bool { return c.RunningChildOrDAG }},
		"held_dag":            {jobCase("dag", "held"), func(c ArchiveCandidate) bool { return c.RunningChildOrDAG }},
		"live_worker_command": {jobCase("command", "running"), func(c ArchiveCandidate) bool { return c.LiveWorker }},
		"agent_main": {func(t *testing.T, s *Store, c seam.ConversationCoordinate) func() {
			if _, _, err := hub.setRoute(context.Background(), string(c.StandingAgentID), c.ConversationID); err != nil {
				t.Fatal(err)
			}
			return func() {}
		}, func(c ArchiveCandidate) bool { return c.AgentMain }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, from, _ := rehomeFixture(t)
			idle, err := s.ArchiveCandidates(ctx, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range idle {
				if c.ConversationID == from.ConversationID && len(c.BusyReasons()) != 0 {
					t.Fatalf("a fresh conversation is busy before anything was set up: %v", c.BusyReasons())
				}
			}
			undo := tc.make(t, s, from)
			defer undo()
			list, err := s.ArchiveCandidates(ctx, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, c := range list {
				if c.ConversationID == from.ConversationID {
					found = true
					if !tc.flag(c) {
						t.Fatalf("flag for %s not set: %+v", name, c)
					}
				}
			}
			if !found {
				t.Fatal("the conversation is not listed")
			}
			_, err = s.ArchiveForStorageSweep(ctx, from.ConversationID, time.Time{})
			var busy *ArchiveBusyError
			if !errors.As(err, &busy) {
				t.Fatalf("archive of a busy conversation = %v, want *ArchiveBusyError", err)
			}
			files, _ := s.archiveFiles()
			path, _, _ := files.path(string(from.ConversationID))
			if _, statErr := os.Stat(path); statErr != nil {
				t.Fatalf("a busy conversation's transcript was touched: %v", statErr)
			}
		})
	}
}

func jobCase(kind, state string) func(t *testing.T, s *Store, c seam.ConversationCoordinate) func() {
	return func(t *testing.T, s *Store, c seam.ConversationCoordinate) func() {
		job := jobfilesJob(kind+"-1", kind, state, string(c.ConversationID))
		if err := s.homes.Jobs.Write(job); err != nil {
			t.Fatal(err)
		}
		return func() {}
	}
}

// An idle conversation is archived by the storage sweep and the idle filter honours its time.
func TestArchiveForStorageSweepArchivesAnIdleConversation(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	if list, err := s.ArchiveCandidates(ctx, time.Now().Add(-time.Hour)); err != nil || len(list) != 0 {
		t.Fatalf("recently appended conversations listed as idle for an hour: %v, %v", list, err)
	}
	res, err := s.ArchiveForStorageSweep(ctx, from.ConversationID, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if res.OriginalBytes <= 0 || res.CompressedBytes <= 0 {
		t.Fatalf("result %+v", res)
	}
	files, _ := s.archiveFiles()
	if _, err = os.Stat(mustArchivePath(t, files, string(from.ConversationID)) + gzSuffix); err != nil {
		t.Fatalf("not archived: %v", err)
	}
}

func jobfilesJob(id, kind, state, owner string) jobfiles.Job {
	now := time.Now().UTC()
	return jobfiles.Job{ID: id, Kind: kind, State: state, Owner: jobfiles.Owner{ConversationID: owner}, CreatedAt: now, UpdatedAt: now}
}
