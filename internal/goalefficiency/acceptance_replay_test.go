package goalefficiency

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// This exercises actual goal files and the service together, including cold
// reopening and a retained predecessor moved to the archived job folder.
func TestAcceptanceReplayAndIdentity(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := goals.NewStore(h, nil, nil)
	svc := New(h, store, store, store)
	actor := seam.GoalEfficiencyOperatorContext{PrincipalID: "principal", Actor: seam.GoalActorOperator, SourceConversationID: "c"}
	create := func(i int) (seam.GoalReceipt, seam.GoalReceipt) {
		id := fmt.Sprint(i)
		coord := seam.ConversationCoordinate{ConversationID: seam.OpaqueID("c" + id), StandingAgentID: "a", HeadID: "h"}
		spec := seam.GoalSpec{Objective: "goal", Target: seam.GoalTarget{StandingAgentID: "a", Original: coord}}
		who := seam.GoalCommandContext{PrincipalID: actor.PrincipalID, Actor: actor.Actor, DirectHumanRequest: true}
		initial, e := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID("create" + id), Action: seam.GoalCreate, Spec: &spec}, who)
		if e != nil {
			t.Fatal(e)
		}
		complete, e := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID("complete" + id), Action: seam.GoalComplete, GoalID: initial.GoalID, GoalRevision: initial.Revision, Completion: &seam.GoalCompletion{Summary: "done"}}, who)
		if e != nil {
			t.Fatal(e)
		}
		return initial, complete
	}
	initial, first := create(1)
	_, second := create(2)
	for i, receipt := range []seam.GoalReceipt{first, second} {
		_, err := store.AppendGoalAccountingSnapshot(ctx, seam.GoalAccountingSnapshot{GoalID: receipt.GoalID, GoalRevision: receipt.Revision, CompletionReceiptID: receipt.ReceiptID, EvidenceFingerprint: fmt.Sprintf("evidence-%d", i), State: "settled", Accounting: seam.GoalAccountingView{Coverage: "complete", Attempts: []seam.GoalAttemptAccounting{{Membership: seam.GoalUsageMembership{AttemptID: seam.OpaqueID(fmt.Sprintf("attempt-%d", i))}, Coverage: "complete"}}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	command := seam.GoalEfficiencyAcceptanceCommand{SchemaVersion: seam.SchemaGoalEfficiencyAcceptance, CommandID: "accept-one", Action: seam.GoalEfficiencyAccept, GoalID: first.GoalID, GoalRevision: first.Revision, CompletionReceiptID: first.ReceiptID, ComparableScope: "same scope", Complexity: "same size", Summary: "accepted", EvidenceRefs: []seam.OpaqueID{"proof"}}
	wrongRevision := command
	wrongRevision.CommandID, wrongRevision.GoalRevision = "wrong-revision", initial.Revision
	if _, err := svc.RecordAcceptance(ctx, wrongRevision, actor); err == nil {
		t.Fatal("accepted completion receipt for a different revision")
	} else {
		var typed seam.TypedError
		if !errors.As(err, &typed) || !strings.Contains(typed.Message, "revision 2") {
			t.Fatalf("missing precise typed revision: %v", err)
		}
	}

	const callers = 8
	results := make(chan seam.GoalEfficiencyAcceptanceEvent, callers)
	errors := make(chan error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			event, e := svc.RecordAcceptance(ctx, command, actor)
			results <- event
			errors <- e
		}()
	}
	wg.Wait()
	close(results)
	close(errors)
	for e := range errors {
		if e != nil {
			t.Fatal(e)
		}
	}
	var firstID seam.OpaqueID
	for event := range results {
		if firstID == "" {
			firstID = event.AcceptanceID
		}
		if event.AcceptanceID != firstID {
			t.Fatalf("replay returned different event: %s and %s", firstID, event.AcceptanceID)
		}
	}
	changed := command
	changed.GoalID, changed.GoalRevision, changed.CompletionReceiptID = second.GoalID, second.Revision, second.ReceiptID
	if _, err := svc.RecordAcceptance(ctx, changed, actor); err == nil {
		t.Fatal("reused command ID with a different goal")
	}
	if err := h.Jobs.Archive(string(first.GoalID)); err != nil {
		t.Fatal(err)
	}
	h2, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	store2 := goals.NewStore(h2, nil, nil)
	svc = New(h2, store2, store2, store2)
	replayed, err := svc.RecordAcceptance(ctx, command, actor)
	if err != nil || replayed.AcceptanceID != firstID {
		t.Fatalf("archived replay: %+v %v", replayed, err)
	}
	if _, err := svc.RecordAcceptance(ctx, changed, actor); err == nil {
		t.Fatal("archived command allowed changed goal")
	}
	// Existing goal files predate payload fingerprints; their retained event
	// still supports normalized replay and rejects changed identities.
	var legacy jobfiles.Job
	// Archive files the envelope under its month folder (jobs/archive/goal/<YYYY-MM>/).
	monthPaths, globErr := filepath.Glob(filepath.Join(h2.Files.Root(), "jobs", "archive", "goal", "*", string(first.GoalID)+".json"))
	if globErr != nil || len(monthPaths) != 1 {
		t.Fatalf("archived goal envelope: %v %v", monthPaths, globErr)
	}
	archivePath := "jobs/archive/goal/" + filepath.Base(filepath.Dir(monthPaths[0])) + "/" + string(first.GoalID) + ".json"
	if err := h2.Files.ReadJSON(archivePath, &legacy); err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(legacy.Body, &body); err != nil {
		t.Fatal(err)
	}
	delete(body, "efficiency_acceptance_commands")
	legacy.Body, err = json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if err := h2.Files.WriteJSON(archivePath, legacy); err != nil {
		t.Fatal(err)
	}
	if replayed, err = svc.RecordAcceptance(ctx, command, actor); err != nil || replayed.AcceptanceID != firstID {
		t.Fatalf("legacy replay: %+v %v", replayed, err)
	}
	if _, err := svc.RecordAcceptance(ctx, changed, actor); err == nil {
		t.Fatal("legacy command allowed changed goal")
	}

	wrongRelated := seam.GoalEfficiencyAcceptanceCommand{SchemaVersion: seam.SchemaGoalEfficiencyAcceptance, CommandID: "wrong-revoke", Action: seam.GoalEfficiencyRevoke, GoalID: second.GoalID, GoalRevision: second.Revision, RelatedAcceptanceID: firstID, Summary: "reason"}
	if _, err := svc.RecordAcceptance(ctx, wrongRelated, actor); err == nil {
		t.Fatal("accepted a revocation for another goal")
	}
	successor := changed
	successor.CommandID, successor.SupersedesAcceptanceID = "successor", firstID
	newEvent, err := svc.RecordAcceptance(ctx, successor, actor)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := svc.RecordAcceptance(ctx, successor, actor)
	if err != nil || repeat.AcceptanceID != newEvent.AcceptanceID {
		t.Fatalf("successor replay: %+v %v", repeat, err)
	}
	all, err := store2.EfficiencyAcceptances(ctx, actor.PrincipalID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	chain, err := loadAcceptanceLineage(all, newEvent)
	if err != nil || len(chain) != 2 {
		t.Fatalf("retained lineage: %+v %v", chain, err)
	}
	if state, why := acceptanceLineageStatus(all, chain); state != "complete" {
		t.Fatalf("replay branched lineage: %s %s", state, why)
	}
	snapshots, attempts, state, why := collectLineageEvidence(ctx, store2, store2, store2, chain)
	if state != "complete" || len(snapshots) != 2 || len(attempts) != 2 {
		t.Fatalf("archived completion evidence: state=%s reason=%s snapshots=%d attempts=%d", state, why, len(snapshots), len(attempts))
	}
	wrongPrincipal := chain[1]
	wrongPrincipal.PrincipalID = "another-principal"
	if _, err := store2.ReadEfficiencyCompletionEvidence(ctx, wrongPrincipal); err == nil {
		t.Fatal("accepted another principal's retained evidence")
	}
	wrongDigest := chain[1]
	wrongDigest.SpecDigest = "wrong"
	if _, err := store2.ReadEfficiencyCompletionEvidence(ctx, wrongDigest); err == nil {
		t.Fatal("accepted altered specification evidence")
	}
	// A broken retained envelope must not be silently skipped when checking IDs.
	if err := os.WriteFile(filepath.Join(root, "jobs", "goal", "broken.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	unique := successor
	unique.CommandID = "unseen-command"
	if _, err := svc.RecordAcceptance(ctx, unique, actor); err == nil {
		t.Fatal("unreadable retained envelope allowed a new acceptance")
	}
}
