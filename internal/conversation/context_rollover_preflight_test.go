package conversation

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A successor whose own facts say something other than the rollover would
// have written keeps its link. A step it already states is not rewritten, and
// a handoff entry that differs is left as it is.
func TestRolloverSetupDisagreementKeepsLink(t *testing.T) {
	for _, damage := range []string{"wrong_owner", "wrong_head", "wrong_handoff"} {
		t.Run(damage, func(t *testing.T) {
			ctx := context.Background()
			s, parent, successor := rehomeFixture(t)
			if err := hub.setWorkspace(parent.ConversationID, workspaceEntry{Path: "fixture-workspace", Revision: 1}); err != nil {
				t.Fatal(err)
			}
			ownHead := successor.HeadID
			if damage == "wrong_head" {
				successor.HeadID = "different-head"
			}
			if damage == "wrong_handoff" {
				successor = seam.ConversationCoordinate{ConversationID: "new-successor", StandingAgentID: parent.StandingAgentID, HeadID: "new-head", Generation: 1}
			}
			at := time.Now().UTC()
			view := seam.ContextRollover{CommandID: "setup-conflict", Phase: "committed", Predecessor: parent, Successor: &successor, UpdatedAt: at}
			if damage == "wrong_handoff" {
				view.Bootstrap = "expected handoff"
			}
			fact := rolloverFact{View: view, Title: "continued", TitleSource: "manual"}
			files := s.transcriptFiles
			if err := files.AppendFact(ctx, string(successor.ConversationID), factRollover, fact); err != nil {
				t.Fatal(err)
			}
			if damage == "wrong_owner" {
				if err := files.AppendFact(ctx, string(successor.ConversationID), factRoot, ConversationRoot{StandingAgentID: "other-agent"}); err != nil {
					t.Fatal(err)
				}
			}
			if damage == "wrong_handoff" {
				if err := files.AppendFact(ctx, string(successor.ConversationID), factRoot, ConversationRoot{StandingAgentID: string(parent.StandingAgentID)}); err != nil {
					t.Fatal(err)
				}
				content, err := encodeContent(contentPtr("different handoff"))
				if err != nil {
					t.Fatal(err)
				}
				id := string(successor.ConversationID)
				_, err = files.AppendCopiedMessages(ctx, id, []Message{{MessageID: rolloverHandoffEntryIDs(id).user, ConversationID: id, Generation: 1, Role: "user", Outcome: seam.OutcomeCompleted,
					CreatedAt: at, Content: content, Provenance: &seam.TranscriptProvenance{Kind: seam.TranscriptSourceAutomated, ProducerKind: "context.rollover", ConversationID: parent.ConversationID}}})
				if err != nil {
					t.Fatal(err)
				}
			}
			path, _, err := files.path(string(successor.ConversationID))
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.rebuildCommittedRollovers(ctx, files); err != nil {
				t.Fatal(err)
			}
			assertRolloverSuccessor(t, s, parent.ConversationID, successor.ConversationID)
			if damage == "wrong_handoff" {
				after, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(before, after) {
					t.Fatalf("a differing handoff entry was overwritten: %v", err)
				}
				return
			}
			var head Head
			if found, err := files.ReadFact(ctx, string(successor.ConversationID), factHead, &head); err != nil || !found || head.HeadID != string(ownHead) {
				t.Fatalf("the successor's own head changed: %+v found=%v err=%v", head, found, err)
			}
		})
	}
}

func TestRolloverSetupPartialRetriesExactly(t *testing.T) {
	for _, initial := range []string{"fact_only", "one_handoff_message"} {
		t.Run(initial, func(t *testing.T) { testRolloverSetupPartialRetriesExactly(t, initial) })
	}
}

func testRolloverSetupPartialRetriesExactly(t *testing.T, initial string) {
	t.Helper()
	ctx := context.Background()
	s, parent, _ := rehomeFixture(t)
	succ := seam.ConversationCoordinate{ConversationID: "partial-successor", StandingAgentID: parent.StandingAgentID, HeadID: "partial-head", Generation: 1}
	fact := rolloverFact{View: seam.ContextRollover{CommandID: "partial-link", Phase: "committed", Predecessor: parent, Successor: &succ,
		Bootstrap: "preserved handoff", UpdatedAt: time.Now().UTC()}, Title: "continued", TitleSource: "manual"}
	if err := s.transcriptFiles.AppendFact(ctx, string(succ.ConversationID), factRollover, fact); err != nil {
		t.Fatal(err)
	}
	if initial == "one_handoff_message" {
		id := string(succ.ConversationID)
		if err := s.transcriptFiles.AppendFact(ctx, id, factRoot, ConversationRoot{StandingAgentID: string(succ.StandingAgentID), CreatedAt: fact.View.UpdatedAt, AdmissionCoverageVersion: 1}); err != nil {
			t.Fatal(err)
		}
		content, err := encodeContent(contentPtr(fact.View.Bootstrap))
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.transcriptFiles.AppendCopiedMessages(ctx, id, []Message{{MessageID: rolloverHandoffEntryIDs(id).user, ConversationID: id,
			Generation: 1, Role: "user", Outcome: seam.OutcomeCompleted, CreatedAt: fact.View.UpdatedAt, Content: content,
			Provenance: &seam.TranscriptProvenance{Kind: seam.TranscriptSourceAutomated, ProducerKind: "context.rollover", ConversationID: parent.ConversationID}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.rebuildCommittedRollovers(ctx, s.transcriptFiles); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ReadContextSuccessor(ctx, parent.ConversationID); err != nil || got.Successor == nil || *got.Successor != succ {
		t.Fatalf("first recovery=%+v err=%v", got, err)
	}
	path, _, err := s.transcriptFiles.path(string(succ.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.rebuildCommittedRollovers(ctx, s.transcriptFiles); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("retry rewrote successor: %v", err)
	}
}

// A successor whose root names another standing agent does not hide the chain
// from its predecessors, and an unrelated conversation is untouched.
func TestRolloverRootDisagreementKeepsChain(t *testing.T) {
	ctx := context.Background()
	s, a, b := rehomeFixture(t)
	c, err := createRootWithTitleSource(ctx, "agent", "C", "manual")
	if err != nil {
		t.Fatal(err)
	}
	unrelated, err := createRootWithTitleSource(ctx, "agent", "Unrelated", "manual")
	if err != nil {
		t.Fatal(err)
	}
	retainedRolloverLink(t, s.transcriptFiles, "ab", a, b)
	retainedRolloverLink(t, s.transcriptFiles, "bc", b, c)
	if err = s.transcriptFiles.AppendFact(ctx, string(c.ConversationID), factRoot, ConversationRoot{StandingAgentID: "wrong-agent"}); err != nil {
		t.Fatal(err)
	}
	if err = s.rebuildCommittedRollovers(ctx, s.transcriptFiles); err != nil {
		t.Fatal(err)
	}
	assertRolloverSuccessor(t, s, a.ConversationID, b.ConversationID)
	assertRolloverSuccessor(t, s, b.ConversationID, c.ConversationID)
	if _, err = s.SubmitInbox(ctx, localGateCommand(a.ConversationID)); err == nil {
		t.Fatal("input was admitted to the old A conversation")
	}
	assertRolloverSuccessor(t, s, unrelated.ConversationID, "")
	if _, err = s.SubmitInbox(ctx, localGateCommand(unrelated.ConversationID)); err != nil {
		t.Fatalf("unrelated input refused: %v", err)
	}
}
