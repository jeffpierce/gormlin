package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// rosterBenchFixture is rosterPrincipalFixture for a benchmark: one admitted
// child per owner, each with its own retained assignment job and title.
func rosterBenchFixture(b *testing.B, rows []seam.WorkProducerIdentity) (*Store, *homes.Homes) {
	b.Helper()
	root := b.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		b.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		b.Fatal(err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, owner := range rows {
		id := seam.OpaqueID(fmt.Sprintf("roster-bench-%04d", i))
		child := seam.OpaqueID(string(id) + "-child")
		if err := s.transcriptFiles.AppendFact(context.Background(), string(child), factMeta, ConversationMeta{Title: string(id), Revision: 1}); err != nil {
			b.Fatal(err)
		}
		admission := seam.ChildAdmission{WorkOriginID: id, OperationID: seam.OpaqueID(fmt.Sprintf("op-%d", i)), Producer: owner, ProducerRevision: 1,
			Source: seam.ConversationCoordinate{ConversationID: owner.ConversationID, StandingAgentID: owner.StandingAgentID},
			Child:  seam.ConversationCoordinate{ConversationID: child, StandingAgentID: "child-agent"}, CreatedAt: base.Add(time.Duration(i) * time.Second)}
		body, err := json.Marshal(childOriginRecord{Admission: admission})
		if err != nil {
			b.Fatal(err)
		}
		if err = h.Jobs.Write(jobfiles.Job{ID: string(id), Kind: childJobKind, State: jobfiles.StateRunning, CreatedAt: admission.CreatedAt, Body: body}); err != nil {
			b.Fatal(err)
		}
	}
	return s, h
}

// BenchmarkWorkerRosterRead times one roster page and the Board's read of
// every page against 200 spawned workers and 1,000 other job files, and the
// retained-inventory scan each page makes on its own.
//
//	go test -run xxx -bench WorkerRosterRead -benchtime 10x ./internal/conversation
func BenchmarkWorkerRosterRead(b *testing.B) {
	owners := make([]seam.WorkProducerIdentity, 200)
	for i := range owners {
		owners[i] = rosterOwner("p", fmt.Sprintf("r%d", i%5), fmt.Sprintf("parent-%d", i%5))
	}
	s, h := rosterBenchFixture(b, owners)
	for i := 0; i < 1000; i++ {
		if err := h.Jobs.Write(jobfiles.Job{ID: fmt.Sprintf("other-%04d", i), Kind: "command", State: jobfiles.StateDone, CreatedAt: time.Now(), Body: []byte(`{"record":{}}`)}); err != nil {
			b.Fatal(err)
		}
	}
	ctx := context.Background()
	if _, err := s.ReadWorkerRoster(ctx, "p", "", "", 30); err != nil {
		b.Fatal(err)
	}
	b.Run("first_page", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := s.ReadWorkerRoster(ctx, "p", "", "", 30); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("every_page", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			cursor, pages := "", 0
			for {
				page, err := s.ReadWorkerRoster(ctx, "p", "", cursor, 30)
				if err != nil {
					b.Fatal(err)
				}
				pages++
				if page.NextCursor == "" {
					break
				}
				cursor = page.NextCursor
			}
			if i == 0 {
				b.Logf("pages per Board read: %d", pages)
			}
		}
	})
	b.Run("retained_scan", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := h.Jobs.ScanRetained(ctx, func(jobfiles.RetainedEntry) error { return nil }); err != nil {
				b.Fatal(err)
			}
		}
	})
}
