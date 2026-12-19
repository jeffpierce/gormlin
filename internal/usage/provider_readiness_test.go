package usage

import (
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

func readinessFixture() (ProviderRouteAttemptCoordinate, attemptState) {
	route := ProviderRouteAttemptCoordinate{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", RouteGeneration: 2, CredentialReferenceID: "ref", CredentialGeneration: 1}
	now := time.Now().UTC()
	a := seam.UsageAttribution{ConversationID: "chat", AttemptID: "b", OperationID: "op", AdmittedAt: now, CredentialReferenceID: route.CredentialReferenceID, CredentialGeneration: 1,
		SelectedBinding: seam.BindingCoordinate{AccountID: route.AccountID, RouteInstanceID: route.RouteInstanceID, RouteTypeID: route.RouteTypeID, RouteGeneration: 1}}
	return route, attemptState{view: seam.UsageAttemptView{Attribution: a, DispatchedAt: &now, FinishedAt: &now, Outcome: "completed"}}
}

func TestLatestRouteLiveAndReplay(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := usagelog.New(files, nil)
	route, winner := readinessFixture()
	live := newBook()
	for _, id := range []seam.OpaqueID{"b", "a", "c", "d", "e", "f"} {
		st := winner
		st.view.Attribution.AttemptID = id
		switch id {
		case "c":
			earlier := st.view.FinishedAt.Add(-time.Second)
			st.view.FinishedAt = &earlier
		case "d":
			st.view.Attribution.CredentialGeneration++
		case "e":
			st.view.DispatchedAt = nil
		case "f":
			st.view.Attribution.SelectedBinding.RouteTypeID = "other"
		}
		live.put(st)
		if err := log.AppendRequired(lineFor(st, nil)); err != nil {
			t.Fatal(err)
		}
	}
	replay := newBook()
	replay.replay(log)
	for _, book := range []*book{live, replay} {
		s := &Store{attempts: book}
		got, err := s.ReadLatestProviderRouteAttempt(t.Context(), "read", route)
		if err != nil || got == nil || got.AttemptID != "b" || got.RouteGeneration != 1 {
			t.Fatalf("latest: %+v, %v", got, err)
		}
		got.Outcome = "changed"
		pending := winner
		pending.view.Attribution.AttemptID = "z"
		pending.view.FinishedAt = nil
		book.put(pending)
		got, err = s.ReadLatestProviderRouteAttempt(t.Context(), "read", route)
		if err != nil || got == nil || got.Outcome != "completed" || got.AttemptID != "b" {
			t.Fatalf("pending: %+v, %v", got, err)
		}
		later := winner.view.FinishedAt.Add(time.Second)
		pending.view.FinishedAt = &later
		book.put(pending)
		got, err = s.ReadLatestProviderRouteAttempt(t.Context(), "read", route)
		if err != nil || got == nil || got.AttemptID != "z" {
			t.Fatalf("finished: %+v, %v", got, err)
		}
	}
}

// Reading one result must not allocate a copy of every matching attempt.
func TestLatestRouteAllocationsDoNotGrowWithHistory(t *testing.T) {
	route, st := readinessFixture()
	s := &Store{attempts: newBook()}
	read := func() {
		got, err := s.ReadLatestProviderRouteAttempt(t.Context(), "read", route)
		if err != nil || got == nil {
			t.Fatalf("read: %v, %v", got, err)
		}
	}
	s.attempts.put(st)
	one := testing.AllocsPerRun(10, read)
	for i := 0; i < 100; i++ {
		st.view.Attribution.AttemptID = seam.OpaqueID(fmt.Sprint(i))
		s.attempts.put(st)
	}
	if many := testing.AllocsPerRun(10, read); many > one {
		t.Fatalf("allocations/read grew from %g to %g", one, many)
	}
}

func BenchmarkLatestRoute(b *testing.B) {
	for _, n := range []int{1, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			route, st := readinessFixture()
			s := &Store{attempts: newBook()}
			for i := 0; i < n; i++ {
				st.view.Attribution.AttemptID = seam.OpaqueID(fmt.Sprint(i))
				s.attempts.put(st)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				got, err := s.ReadLatestProviderRouteAttempt(b.Context(), "read", route)
				if err != nil || got == nil {
					b.Fatal(err)
				}
			}
		})
	}
}
