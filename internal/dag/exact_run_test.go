package dag

import (
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestExactRunSaveRejectsChangedOrArchivedEnvelope(t *testing.T) {
	for _, change := range []string{"changed", "archived"} {
		t.Run(change, func(t *testing.T) {
			h, err := homestest.Open(t, t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			s := &Store{homes: h, log: slog.Default()}
			run := &runDoc{RunID: "run", State: "completed", CreatedAt: now()}
			if err := s.persist(run); err != nil {
				t.Fatal(err)
			}
			_, expected, err := s.exactRun(run.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if change == "archived" {
				err = h.Jobs.Archive(expected.ID)
			} else {
				newer := expected
				newer.Title = "changed separately"
				err = h.Jobs.Write(newer)
			}
			if err != nil {
				t.Fatal(err)
			}
			before, archived, err := h.Jobs.ReadRetained(expected.ID)
			if err != nil {
				t.Fatal(err)
			}

			finish, err := s.beginExactRunWrite(run.RunID)
			if err != nil {
				t.Fatal(err)
			}
			var notices []func()
			lock := s.runLock(run.RunID)
			lock.Lock()
			run.State = "cancelled"
			attempted, err := s.persistExactRun(expected, run, &notices, false)
			lock.Unlock()
			finish()
			flushRunNotices(&notices)
			var typed seam.TypedError
			if attempted || !errors.As(err, &typed) || typed.Code != seam.CodeDAGConflict || typed.UnderlyingCause.Type != "run_changed" {
				t.Fatalf("expected run_changed before write, got attempted=%v err=%v", attempted, err)
			}
			after, afterArchived, err := h.Jobs.ReadRetained(expected.ID)
			if err != nil || afterArchived != archived || !sameExactEnvelope(after, before) {
				t.Fatalf("exact save overwrote or moved the retained envelope: archived=%v err=%v", afterArchived, err)
			}
		})
	}
}
