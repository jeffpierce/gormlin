package conversation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestListReadsFollowWrites reads the conversation list and the worker roster
// from several goroutines while turns are committed and assignment jobs are
// rewritten, then checks that the next reads show exactly what was written,
// including files another process wrote or damaged.
func TestListReadsFollowWrites(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "transcripts")
	for _, d := range []string{dir, filepath.Join(root, jobfiles.Folder)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 6; i++ {
		writeProfileTranscript(t, dir, i, 2, base.Add(time.Duration(i)*time.Hour))
	}
	const children = 12
	for i := 0; i < children; i++ {
		writeProfileJob(t, root, childAssignmentJob(t, i, base, profileConversationID(3+i%3)))
	}
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Settings.Write(sectionStandingRoutes, map[string]string{StandingAgentID: profileConversationID(0)}); err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err = s.EnableTranscriptFiles(dir); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	catalog := func() ([]seam.ConversationCatalogEntry, error) {
		page, err := s.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 100})
		return page.Conversations, err
	}
	roster := func() (map[seam.OpaqueID]seam.WorkerRosterRow, error) {
		rows, cursor := map[seam.OpaqueID]seam.WorkerRosterRow{}, ""
		for {
			page, err := s.ReadWorkerRoster(ctx, "p", "", cursor, 5)
			if err != nil {
				return nil, err
			}
			for _, row := range page.Rows {
				rows[row.WorkOriginID] = row
			}
			if cursor = page.NextCursor; cursor == "" {
				return rows, nil
			}
		}
	}

	if _, err = catalog(); err != nil {
		t.Fatal(err)
	}
	if _, err = roster(); err != nil {
		t.Fatal(err)
	}
	stop, readers, writers := make(chan struct{}), sync.WaitGroup{}, sync.WaitGroup{}
	var reads atomic.Int64
	// Each write waits for a read to finish after it, so reads and writes
	// interleave however the scheduler runs them.
	readAfter := func() {
		seen, deadline := reads.Load(), time.Now().Add(10*time.Second)
		for reads.Load() == seen && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
	}
	for r := 0; r < 3; r++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, err := catalog(); err != nil {
					t.Error(err)
					return
				}
				// A job write in flight refuses the page, as it did before.
				if _, err := roster(); err != nil && !errors.Is(err, jobfiles.ErrWriteUnconfirmed) {
					t.Error(err)
					return
				}
				reads.Add(1)
			}
		}()
	}
	for c := 0; c < 3; c++ {
		writers.Add(1)
		go func(c int) {
			defer writers.Done()
			for g := int64(3); g <= 8; g++ {
				if err := appendProfileTurn(s.transcriptFiles, profileConversationID(c), g); err != nil {
					t.Error(err)
					return
				}
				readAfter()
			}
		}(c)
	}
	writers.Add(1)
	go func() {
		defer writers.Done()
		for round := 0; round < 24; round++ {
			job, err := h.Jobs.Read(profileChildJobID(round % children))
			if err == nil {
				job.State, job.Cause = []string{jobfiles.StateFailed, jobfiles.StateDone}[round%2], fmt.Sprintf("round %d", round)
				err = h.Jobs.Write(job)
			}
			if err != nil {
				t.Error(err)
				return
			}
			readAfter()
		}
	}()
	writers.Wait()
	during := reads.Load()
	close(stop)
	readers.Wait()
	if during == 0 {
		t.Fatal("no read finished while the writers ran")
	}
	t.Logf("%d list reads finished while the writers ran", during)

	rows, err := catalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		want := 4
		if strings.Compare(string(row.ConversationID), profileConversationID(3)) < 0 {
			want = 16
		}
		if row.MessageCount != want {
			t.Fatalf("%s shows %d messages, want %d", row.ConversationID, row.MessageCount, want)
		}
	}
	checkRoster := func() {
		t.Helper()
		shown, err := roster()
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < children; i++ {
			job, err := h.Jobs.Read(profileChildJobID(i))
			if err != nil || !strings.HasSuffix(shown[seam.OpaqueID(job.ID)].Reason, job.State+withCause(job.Cause)) {
				t.Fatalf("%s shows %q, the job file says %s %q (%v)", job.ID, shown[seam.OpaqueID(job.ID)].Reason, job.State, job.Cause, err)
			}
		}
	}
	checkRoster()

	// Another process adds a conversation and rewrites an assignment.
	writeProfileTranscript(t, dir, 6, 1, base.Add(9*time.Hour))
	if rows, err = catalog(); err != nil || len(rows) != 7 {
		t.Fatalf("a transcript written elsewhere is not listed: %d rows, %v", len(rows), err)
	}
	job, err := h.Jobs.Read(profileChildJobID(0))
	if err != nil {
		t.Fatal(err)
	}
	job.State, job.Cause = jobfiles.StateCancelled, "stopped elsewhere"
	writeProfileJob(t, root, job)
	checkRoster()
	if err = os.WriteFile(filepath.Join(root, jobfiles.Folder, profileChildJobID(1)+".json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = roster(); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Fatalf("a damaged assignment did not refuse the roster: %v", err)
	}
}

func withCause(text string) string {
	if text == "" {
		return ""
	}
	return ": " + text
}
