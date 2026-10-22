package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCatalogMarksOnlyOriginBackedChildren(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "child-provenance.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := s.OpenEndpoint(ctx, "child-provenance-test")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fork, err := createRootTx(ctx, tx, route.Target.StandingAgentID, "User fork")
	if err != nil {
		t.Fatal(err)
	}
	child, err := createRootTx(ctx, tx, route.Target.StandingAgentID, "Spawned child")
	if err != nil {
		t.Fatal(err)
	}
	for _, conversation := range []seam.ConversationCoordinate{fork, child} {
		if _, err = tx.Exec(ctx, `UPDATE conversation_metadata SET root_conversation_id=?,parent_conversation_id=?,branch_head_id=? WHERE conversation_id=?`,
			string(route.Target.ConversationID), string(route.Target.ConversationID), string(route.Target.HeadID), string(conversation.ConversationID)); err != nil {
			t.Fatal(err)
		}
	}
	producer := seam.WorkProducerIdentity{Kind: "message", ResourceID: "resource", PrincipalID: endpoint.PrincipalID,
		StandingAgentID: route.Target.StandingAgentID, ConversationID: route.Target.ConversationID}
	admission := seam.ChildAdmission{WorkOriginID: "child-origin", Producer: producer, Source: route.Target,
		Child: child, RootConversationID: route.Target.ConversationID}
	receipt, err := json.Marshal(admission)
	if err != nil {
		t.Fatal(err)
	}
	command, err := json.Marshal(seam.ChildCreateCommand{CommandID: "child-command", Source: route.Target, ChildStandingAgentID: child.StandingAgentID, Title: "Spawned child"})
	if err != nil {
		t.Fatal(err)
	}
	created := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO work_origins(work_origin_id,origin_kind,producer_key,producer_kind,resource_id,principal_id,standing_agent_id,
		producer_conversation_id,command_id,producer_revision,source_conversation_id,source_standing_agent_id,source_head_id,source_generation,
		destination_conversation_id,destination_standing_agent_id,destination_head_id,destination_generation,child_conversation_id,child_standing_agent_id,
		child_head_id,child_generation,root_conversation_id,config_revision,request_digest,accepted_command_json,result_json,operation_id,trace_id,receipt_id,created_at)
		VALUES('child-origin','child','producer-key','message','resource',?,?,?,?,1,?,?,?,?,?,?,?,?,?,?,?,?,?,1,'digest',?,?, 'admission-op','trace','receipt',?)`,
		string(endpoint.PrincipalID), string(route.Target.StandingAgentID), string(route.Target.ConversationID), "child-command",
		string(route.Target.ConversationID), string(route.Target.StandingAgentID), string(route.Target.HeadID), route.Target.Generation,
		string(child.ConversationID), string(child.StandingAgentID), string(child.HeadID), child.Generation,
		string(child.ConversationID), string(child.StandingAgentID), string(child.HeadID), child.Generation,
		string(route.Target.ConversationID), string(command), string(receipt), created)
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	catalog, err := s.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	seenFork, seenChild := false, false
	for _, entry := range catalog.Conversations {
		switch entry.ConversationID {
		case fork.ConversationID:
			seenFork, err = true, nil
			if entry.SpawnedChild {
				t.Fatal("parented user fork was classified as a spawned child")
			}
		case child.ConversationID:
			seenChild = entry.SpawnedChild
		}
	}
	if !seenFork || !seenChild {
		t.Fatalf("catalog lost user fork or child provenance: fork=%t child=%t", seenFork, seenChild)
	}
}

func TestWorkerRosterCursorIsPinnedToParentScope(t *testing.T) {
	want := workerRosterCursor{ParentConversationID: "parent-a", CreatedAt: "2026-10-17T00:00:00Z", WorkOriginID: "origin-a"}
	raw, err := makeWorkerRosterCursor(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseWorkerRosterCursor(raw, "parent-a")
	if err != nil || got != want {
		t.Fatalf("scoped cursor did not round-trip: %#v %v", got, err)
	}
	if _, err = parseWorkerRosterCursor(raw, "parent-b"); err == nil {
		t.Fatal("cursor was accepted under another parent's scope")
	}
}
