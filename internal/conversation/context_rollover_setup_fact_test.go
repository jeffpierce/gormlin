package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRolloverSetupExactFactReadback(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		t.Run(map[bool]string{false: "same", true: "changed"}[mismatch], func(t *testing.T) {
			ctx := context.Background()
			s, from, _ := rehomeFixture(t)
			to := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: from.StandingAgentID, HeadID: seam.NewOpaqueID(), Generation: 1}
			// A minted successor starts at generation 1 with its handoff, and its
			// rollover fact is the first line of its transcript.
			fact := rolloverFact{View: seam.ContextRollover{CommandID: seam.NewOpaqueID(), Predecessor: from, Successor: &to, Bootstrap: "continue from the closeout", UpdatedAt: time.Now().UTC()}, Title: "continued"}
			root := ConversationRoot{StandingAgentID: string(to.StandingAgentID), CreatedAt: fact.View.UpdatedAt, AdmissionCoverageVersion: 1}
			files := s.transcriptFiles
			if err := files.AppendFact(ctx, string(to.ConversationID), factRollover, fact); err != nil {
				t.Fatal(err)
			}
			if err := files.AppendFact(ctx, string(to.ConversationID), factRoot, root); err != nil {
				t.Fatal(err)
			}
			unlockConv1 := files.lockConv(string(to.ConversationID), "test")
			state, _, _, err := files.state(string(to.ConversationID))
			if err != nil {
				unlockConv1()
				t.Fatal(err)
			}
			entry := state.ordered[len(state.ordered)-1].EntryID
			unlockConv1()
			if mismatch {
				root.StandingAgentID = "different"
			}
			raw, err := json.Marshal(root)
			if err != nil {
				t.Fatal(err)
			}
			record := &rolloverRecord{setupFact: &rolloverSetupFactAttempt{}}
			recordRolloverSetupFactFailure(context.WithValue(ctx, rolloverSetupFactKey{}, record.setupFact), string(to.ConversationID), factRoot, raw, &TranscriptAppendError{ConversationID: string(to.ConversationID), EntryID: entry, MayHaveWritten: true, Err: errors.New("uncertain acknowledgement")})
			_, err = s.completeRolloverSuccessorRecorded(ctx, files, fact, record)
			if mismatch && err == nil {
				t.Fatal("accepted different saved payload")
			}
			if !mismatch && err != nil {
				t.Fatal(err)
			}
			unlockConv2 := files.lockConv(string(to.ConversationID), "test")
			state, _, _, err = files.state(string(to.ConversationID))
			if err != nil {
				unlockConv2()
				t.Fatal(err)
			}
			count := 0
			for _, line := range state.ordered {
				if line.Fact == factRoot {
					count++
				}
			}
			unlockConv2()
			if count != 1 {
				t.Fatalf("root facts = %d", count)
			}
		})
	}
}

func TestRolloverWorkspaceRetryPreservesIndependentEdit(t *testing.T) {
	s, _, to := rehomeFixture(t)
	_ = s
	wanted := workspaceEntry{Path: "original", Revision: 1}
	attempt := &rolloverSetupFactAttempt{workspaceID: to.ConversationID, workspace: &wanted}
	changed := workspaceEntry{Path: "changed", Revision: 2}
	if err := hub.setWorkspace(to.ConversationID, changed); err != nil {
		t.Fatal(err)
	}
	if err := retryRolloverWorkspace(attempt); err == nil {
		t.Fatal("replaced an independent workspace edit")
	}
	got, err := hub.workspaceOf(to.ConversationID)
	if err != nil || got != changed {
		t.Fatalf("workspace = %+v, error = %v", got, err)
	}
}
