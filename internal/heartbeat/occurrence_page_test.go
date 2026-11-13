package heartbeat

import (
	"context"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The page and Board read one page of 20 and look for the schedule's last
// occurrence in it, so the first page must hold the newest occurrences even
// after a long-running process has recorded more than a page.
func TestOccurrencePageIsNewestFirst(t *testing.T) {
	s := &Store{homes: &homes.Homes{}, occurrences: map[string]*seam.HeartbeatOccurrence{}}
	for seq := int64(1); seq <= 25; seq++ {
		id := fmt.Sprintf("o%d", seq)
		s.occurrences[id] = &seam.HeartbeatOccurrence{OccurrenceID: seam.OpaqueID(id), PrincipalID: "p", ScheduleID: "s", DueSequence: seq}
	}
	s.occurrences["other"] = &seam.HeartbeatOccurrence{OccurrenceID: "other", PrincipalID: "p", ScheduleID: "s2", DueSequence: 99}
	first, err := s.ListOccurrences(context.Background(), "p", "s", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Occurrences) != 20 || !first.HasMore || first.Occurrences[0].DueSequence != 25 || first.Occurrences[19].DueSequence != 6 || first.NextCursor != "o6" {
		t.Fatalf("first page: %d rows, has_more=%v, first=%d, cursor=%q", len(first.Occurrences), first.HasMore, first.Occurrences[0].DueSequence, first.NextCursor)
	}
	rest, err := s.ListOccurrences(context.Background(), "p", "s", first.NextCursor, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(rest.Occurrences) != 5 || rest.HasMore || rest.Occurrences[0].DueSequence != 5 || rest.Occurrences[4].DueSequence != 1 || rest.NextCursor != "" {
		t.Fatalf("older page: %d rows, has_more=%v, cursor=%q", len(rest.Occurrences), rest.HasMore, rest.NextCursor)
	}
}
