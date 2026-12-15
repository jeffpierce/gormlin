package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPrimeMutationConversationProvenance(t *testing.T) {
	ctx := context.Background()
	store, ordinary, _ := rehomeFixture(t)
	child := seam.ConversationCoordinate{ConversationID: "legacy-child", StandingAgentID: "agent"}
	successor := seam.ConversationCoordinate{ConversationID: "legacy-successor", StandingAgentID: "agent"}
	check := func(id seam.OpaqueID, want bool) {
		t.Helper()
		got, err := store.IsDelegatedConversation(ctx, id)
		if err != nil || got != want {
			t.Fatalf("conversation %s delegated = %v, err = %v, want %v", id, got, err, want)
		}
	}
	check(ordinary.ConversationID, false)

	// Older child transcripts have the initial admission without a root grant.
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
		t.Fatal("missing transcript yielded an operator role")
	}
}
