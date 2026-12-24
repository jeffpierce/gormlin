package conversation

import (
	"context"
	"testing"
)

func TestHandoffRouteSurvivesSummaryFloorAndRestart(t *testing.T) {
	const id = "handoff-route"
	ctx := context.Background()
	root, files := tailFixture(t, id, 3, 1024, 1)
	if err := files.AppendFact(ctx, id, factContextHandoff, contextHandoffFact{CoveredGeneration: 3, SessionMemoryRef: "notes:1", HandoffMemoryRef: "resume:2"}); err != nil {
		t.Fatal(err)
	}
	for i := 4; i <= 9; i++ {
		appendFixtureTurn(t, files, id, i, 1024, 1)
	}
	if err := files.appendContextFloor(ctx, id, 8, "summary"); err != nil {
		t.Fatal(err)
	}
	cold := tailColdFiles(t, root)
	var fact contextHandoffFact
	if found, err := cold.ReadFact(ctx, id, factContextHandoff, &fact); err != nil || found {
		t.Fatalf("fixture did not hide earlier handoff: %v %v", found, err)
	}
	s := &Store{transcriptFiles: cold}
	sessions, handoff, err := s.ReadHandoffRoute(ctx, id)
	if err != nil || sessions != "notes" || handoff != "resume" {
		t.Fatalf("route %q %q: %v", sessions, handoff, err)
	}
}
