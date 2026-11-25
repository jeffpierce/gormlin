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

// Saved child assignments at fractional-second boundaries must all remain
// reachable through the same cursor used by the Board's roster reader, newest
// first, and only the walk's first page reads the retained inventory (the
// Board re-read it on every page, ~12 scans of every child job per refresh).
func TestWorkerRosterPagesContinueNewestFirstOnOneInventory(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err := s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, nanos := range []int{100000000, 110000000, 110000000} {
		id := fmt.Sprintf("cursor-child-%d", i)
		child := seam.OpaqueID(id + "-conversation")
		if err := s.transcriptFiles.AppendFact(ctx, string(child), factMeta, ConversationMeta{Title: id, Revision: 1}); err != nil {
			t.Fatal(err)
		}
		rec := childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: seam.OpaqueID(id), OperationID: seam.OpaqueID(id + "-op"),
			Child:    seam.ConversationCoordinate{ConversationID: child, StandingAgentID: "agent"},
			Producer: seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.OpaqueID(id + "-parent-op"), PrincipalID: "p", StandingAgentID: "parent-agent", ConversationID: "parent"},
			Source:   seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "parent-agent"}, ProducerRevision: 1, CreatedAt: base.Add(time.Duration(nanos))}}
		body, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.Jobs.Write(jobfiles.Job{ID: id, Kind: childJobKind, State: jobfiles.StateDone, CreatedAt: rec.Admission.CreatedAt, Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	cursor := ""
	for i := 0; i < 3; i++ {
		trace := &rosterTrace{}
		page, err := s.readWorkerRosterPage(ctx, "p", "", cursor, 1, trace)
		if err != nil || len(page.Rows) != 1 {
			t.Fatalf("page %d: %+v, %v", i, page, err)
		}
		if wantFrom := map[bool]string{true: "computed", false: "walk"}[i == 0]; trace.inventoryFrom != wantFrom || (i > 0 && trace.scan.Listed != 0) {
			t.Fatalf("page %d inventory from %q (listed %d), want %q", i, trace.inventoryFrom, trace.scan.Listed, wantFrom)
		}
		want := seam.OpaqueID(fmt.Sprintf("cursor-child-%d", 2-i))
		if page.Rows[0].WorkOriginID != want || (i < 2) != (page.NextCursor != "") {
			t.Fatalf("page %d: %+v, want %s", i, page, want)
		}
		cursor = page.NextCursor
	}
	if kept := len(s.rosterFlights.walks.byID); kept != 0 {
		t.Fatalf("a finished walk is still kept (%d)", kept)
	}
	if _, err := s.ReadWorkerRoster(ctx, "p", "", "not-a-time|child", 1); err == nil {
		t.Fatal("malformed timestamp cursor accepted")
	}
}
