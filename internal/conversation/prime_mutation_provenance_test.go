package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPrimeMutationConversationProvenance(t *testing.T) {
	ctx := context.Background()
	store, child, successor := rehomeFixture(t)
	check := func(id seam.OpaqueID, want bool) {
		t.Helper()
		got, err := store.IsDelegatedConversation(ctx, id)
		if err != nil || got != want {
			t.Fatalf("conversation %s delegated = %v, err = %v, want %v", id, got, err, want)
		}
	}
	check(successor.ConversationID, false)

	// Keep only the transcript evidence of the child's first accepted work.
	origin := seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{OriginKind: "child"}}
	if _, err := store.transcriptFiles.AppendAdmission(ctx, string(child.ConversationID), "child-operation", 0, json.RawMessage(`{}`), origin); err != nil {
		t.Fatal(err)
	}
	check(child.ConversationID, true)

	fact := rolloverFact{View: seam.ContextRollover{CommandID: "rollover", Phase: "committed", Predecessor: child, Successor: &successor}}
	if err := store.transcriptFiles.AppendFact(ctx, string(successor.ConversationID), factRollover, fact); err != nil {
		t.Fatal(err)
	}
	if err := store.transcriptFiles.moveToArchive(string(child.ConversationID)); err != nil {
		t.Fatal(err)
	}
	check(successor.ConversationID, true)

	if _, err := store.IsDelegatedConversation(ctx, "missing"); err == nil {
		t.Fatal("missing transcript yielded a provenance decision")
	}
}
