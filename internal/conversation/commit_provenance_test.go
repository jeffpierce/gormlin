package conversation

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Witnessed 2026-10-27 18:33 on the r99 copy: every user message committed
// after the ledger removal was written with "provenance": null and rendered
// as "Unknown source" after a reload. A GUI send is human.
func TestCommitProvenanceOfAGUISendIsHuman(t *testing.T) {
	op := string(seam.NewOpaqueID())
	in := dispatchIntent{OperationID: op, CommandID: string(seam.NewOpaqueID()), ConversationID: "c1",
		Origin: seam.AcceptedOrigin{Kind: "local-gui"}}
	in.Origin.Endpoint.PrincipalID = "p1"
	if err := admitDispatchIntent(in); err != nil {
		t.Fatal(err)
	}
	got := commitProvenance(op)
	if got == nil || got.Kind != seam.TranscriptSourceHuman || got.PrincipalID != "p1" {
		t.Fatalf("provenance = %+v", got)
	}
}
