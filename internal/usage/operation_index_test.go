package usage

import (
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

func TestAttemptsByOperationLiveAndReplay(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := usagelog.New(files, nil)
	live := newBook()
	_, st := readinessFixture()
	for _, id := range []seam.OpaqueID{"b", "a", "other"} {
		st.view.Attribution.AttemptID = id
		if id == "other" {
			st.view.Attribution.OperationID = "unrelated"
		}
		pending := st
		pending.view.FinishedAt = nil
		live.put(pending)
		live.put(st)
		if err := log.AppendRequired(lineFor(st, nil)); err != nil {
			t.Fatal(err)
		}
	}
	replay := newBook()
	replay.replay(log)
	for _, b := range []*book{live, replay} {
		s := &Store{attempts: b}
		for range 2 {
			got, err := s.AttemptsByOperation(t.Context(), "op")
			if err != nil || len(got) != 2 || got[0].Attribution.AttemptID != "a" || got[1].Attribution.AttemptID != "b" {
				t.Fatalf("expected a,b; count=%d err=%v", len(got), err)
			}
			if got[0].FinishedAt == nil || got[0].FinishedAt.IsZero() {
				t.Fatal("stale or aliased finish time")
			}
			*got[0].FinishedAt = time.Time{}
		}
	}
}

func BenchmarkAttemptsByOperation(b *testing.B) {
	for _, n := range []int{1, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			s := &Store{attempts: newBook()}
			_, st := readinessFixture()
			for i := range n {
				id := seam.OpaqueID(fmt.Sprint(i))
				st.view.Attribution.AttemptID = id
				st.view.Attribution.OperationID = id
				s.attempts.put(st)
			}
			b.ReportAllocs()
			for b.Loop() {
				got, err := s.AttemptsByOperation(b.Context(), "0")
				if err != nil || len(got) != 1 {
					b.Fatal(len(got), err)
				}
			}
		})
	}
}
