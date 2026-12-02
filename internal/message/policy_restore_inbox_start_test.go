package message

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const inboxStartParent = "standing-agent-parent"

func inboxStartItem(id string, origin seam.InboxOrigin, ref, text string) seam.InboxItem {
	return seam.InboxItem{ItemID: seam.OpaqueID(id), Origin: origin, SourceRef: ref, Content: seam.TextContent(text), State: "pending"}
}

// inboxStartCommand is the command startInboxTurn hands to Send for a batch.
func inboxStartCommand(items []seam.InboxItem) seam.SendCommand {
	return seam.SendCommand{InboxItems: inboxIDs(items), InboxBatch: items, Input: seam.InboxContent(items)}
}

// inboxStartMixed is a batch with every kind of sender a turn can start from:
// the delegating parent's steer, the operator, a job, and two child results
// (so the batch opens with the child-result digest block).
func inboxStartMixed() []seam.InboxItem {
	result := func(id string) seam.InboxItem {
		item := inboxStartItem("child-"+id, seam.InboxOriginAgent, "child result "+id, "result "+id)
		item.ChildResult = &seam.InboxChildResult{Kind: seam.InboxChildResultV1, ResultID: seam.OpaqueID(id)}
		return item
	}
	return []seam.InboxItem{
		inboxStartItem("steer", seam.InboxOriginAgent, inboxStartParent, "use the other table"),
		inboxStartItem("operator", seam.InboxOriginOperator, "", "and keep it short"),
		inboxStartItem("job", seam.InboxOriginJob, "job j1", "build finished"),
		result("r1"), result("r2"),
	}
}

// restoreInboxStarted parks an inbox-started turn whose checkpoint is the live
// working turns and restores it over the runtime working turns the conversation
// store hands back.
func restoreInboxStarted(t *testing.T, live, durable *seam.WorkingTurnSequence, cmd seam.SendCommand) (*dispatchJob, error) {
	t.Helper()
	job := &dispatchJob{op: &opState{operationID: "operation"}, usageAttemptIDs: []seam.OpaqueID{"previous-attempt"},
		working: live, binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary}}
	prepared, err := makePolicyParkPreparation(job, "pending-attempt", policyCheckpointState{
		Pending:   policyRequestState{Input: cmd.Input},
		Canonical: policyRequestState{WorkingTurns: live},
		Stream:    policyStreamState{StreamID: "stream"},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := decodePolicyCheckpoint(prepared.Checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: "operation"}, Workspace: &seam.AcceptedWorkspace{Path: "."}, RequestSettings: &seam.ModelRequestSettings{}}
	return restoredPolicyJob(seam.PolicyParkContinuation{ParkID: "pending-attempt", Checkpoint: prepared.Checkpoint, Accepted: accepted, Command: cmd},
		state, seam.PolicyParkRuntime{WorkingTurns: durable}, &fakeSink{})
}

// An inbox-started turn parks with sequence 0 as the accepted input alone, the
// same row the conversation store rebuilds (conversation/working_turns.go
// readWorkingTurns) and a build before the sequence-0 inbox links parked. It
// restores at revision 0 (no journal rows: sequence 0 is rebuilt whole) and
// after a tool round (the store's rows are read back), with no links added.
func TestInboxStartedParkRestoresWithoutSequenceZeroLinks(t *testing.T) {
	round := seam.WorkingTurn{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("tool round")}
	for batch, items := range map[string][]seam.InboxItem{
		"parent steer":    {inboxStartItem("steer", seam.InboxOriginAgent, inboxStartParent, "use the other table")},
		"operator":        {inboxStartItem("operator", seam.InboxOriginOperator, "", "continue")},
		"mixed + results": inboxStartMixed(),
	} {
		cmd := inboxStartCommand(items)
		seq0 := seam.WorkingTurn{Sequence: 0, Role: seam.WorkingTurnUser, Content: cloneContent(cmd.Input)}
		for name, tc := range map[string]struct{ live, durable *seam.WorkingTurnSequence }{
			"after a tool round": {
				live:    &seam.WorkingTurnSequence{Revision: 1, Turns: []seam.WorkingTurn{seq0, round}},
				durable: &seam.WorkingTurnSequence{Revision: 1, Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: cmd.Input}, round}},
			},
			"revision 0": {live: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{seq0}}},
		} {
			t.Run(batch+"/"+name, func(t *testing.T) {
				restored, err := restoreInboxStarted(t, tc.live, tc.durable, cmd)
				if err != nil {
					t.Fatalf("inbox-started park with a pre-link checkpoint did not restore: %v", err)
				}
				if !policyJSONEqual(restored.working, tc.live) || len(restored.working.Turns[0].ControlLinks) != 0 {
					t.Fatalf("restored turns are not the checkpoint's: %+v", restored.working)
				}
			})
		}
		// Content still has to match: a different durable input is refused.
		t.Run(batch+"/different durable input", func(t *testing.T) {
			other := &seam.WorkingTurnSequence{Revision: 1, Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("other")}, round}}
			live := &seam.WorkingTurnSequence{Revision: 1, Turns: []seam.WorkingTurn{seq0, round}}
			if _, err := restoreInboxStarted(t, live, other, cmd); err == nil {
				t.Fatal("a durable sequence 0 with different input restored")
			}
		})
	}
}

// startedSourcePlan summarizes everything but a live turn that started from
// items: the committed row of an earlier operation that started from the same
// batch (its authors come from InboxItems) and the live turn's own tool rounds.
// links, when set, are given to the live sequence 0, as a build that wrote
// sequence-0 links did.
func startedSourcePlan(t *testing.T, items []seam.InboxItem, links []seam.WorkingTurnControlLink) contextplan.Plan {
	t.Helper()
	input := seam.InboxContent(items)
	committed := seam.TranscriptEntry{ConversationGeneration: 1, OperationID: "op-before", Input: input, InboxItems: items,
		Provenance: &seam.TranscriptProvenance{Kind: seam.TranscriptSourceAutomated},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
			{Sequence: 0, Role: seam.WorkingTurnUser, Content: input},
			{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("done")}}}}
	live := &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: input, ControlLinks: links},
		{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("tool round")},
		{Sequence: 2, Role: seam.WorkingTurnUser, Content: seam.TextContent("later steer")}}}
	plan, err := contextplan.Prepare(seam.DispatchRequest{
		Command:                         seam.SendCommand{Envelope: seam.Envelope{OperationID: "op-now"}, InboxBatch: items, Input: input},
		History:                         seam.Transcript{Conversation: seam.Conversation{Generation: 1}, Entries: []seam.TranscriptEntry{committed}},
		WorkingTurns:                    live,
		DelegatingParentStandingAgentID: inboxStartParent,
	}, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

// Compaction attributes a started batch per item from the committed row's
// InboxItems and never summarizes the live sequence 0, so sequence-0 links add
// nothing: the same batch with and without them gives the same source bytes and
// digest, each item under its own author.
func TestInboxStartedMixedBatchSourceDoesNotNeedSequenceZeroLinks(t *testing.T) {
	items := inboxStartMixed()
	// The links a build that wrote them gave sequence 0, one per item, over the
	// batch layout: [0] digest, [1] steer label, [2] steer, [3] operator (no
	// label), [4] job label, [5] job, [6] r1 label, [7] r1, [8] r2 label, [9] r2.
	var links []seam.WorkingTurnControlLink
	for i, start := range []int{2, 3, 5, 7, 9} {
		item := items[i]
		links = append(links, seam.WorkingTurnControlLink{InboxItemID: item.ItemID, InboxOrigin: item.Origin, InboxSourceRef: item.SourceRef,
			InboxChildResult: item.ChildResult, InboxBlockStart: start, InboxBlockCount: 1})
	}
	plain, linked := startedSourcePlan(t, items, nil), startedSourcePlan(t, items, links)
	if plain.Source == "" || plain.Source != linked.Source || plain.SourceDigest != linked.SourceDigest {
		t.Fatalf("sequence-0 links changed the summary source:\nplain  %s\nlinked %s", plain.Source, linked.Source)
	}
	var source struct {
		Removed []json.RawMessage `json:"removed_source_data"`
	}
	// The committed row, then one row per closed live cohort (sequences 1 and 2).
	if err := json.Unmarshal([]byte(plain.Source), &source); err != nil || len(source.Removed) != 3 {
		t.Fatalf("want the committed row and the two live rounds in the source: %v %s", err, plain.Source)
	}
	var committed struct {
		Kind     string `json:"kind"`
		TurnData []struct {
			Sequence uint64 `json:"sequence"`
			Quoted   []struct {
				Text, Author string
			} `json:"quoted_data"`
		} `json:"turn_data"`
	}
	if err := json.Unmarshal(source.Removed[0], &committed); err != nil || committed.Kind != "committed_entry" || len(committed.TurnData) != 2 {
		t.Fatalf("first source row is not the committed entry: %v %s", err, source.Removed[0])
	}
	// digest, then label + text for the steer, text for the operator, label +
	// text for the job and each child result.
	want := []string{contextplan.AuthorUnknown, contextplan.AuthorDelegator, contextplan.AuthorDelegator, contextplan.AuthorOperator,
		"inbox:job", "inbox:job", "inbox:agent", "inbox:agent", "inbox:agent", "inbox:agent"}
	got := committed.TurnData[0].Quoted
	if len(got) != len(want) {
		t.Fatalf("committed sequence 0 authors: %+v", got)
	}
	for i := range want {
		if got[i].Author != want[i] {
			t.Fatalf("block %d (%q) author %q, want %q", i, got[i].Text, got[i].Author, want[i])
		}
	}
	// The live turn's sequence 0 is the accepted input, not summarized source.
	for i, wantSeq := range []uint64{1, 2} {
		var rows []struct {
			Sequence *uint64 `json:"sequence"`
		}
		if err := json.Unmarshal(source.Removed[i+1], &rows); err != nil || len(rows) != 1 || rows[0].Sequence == nil || *rows[0].Sequence != wantSeq {
			t.Fatalf("live row %d of the source is not sequence %d: %v %s", i, wantSeq, err, source.Removed[i+1])
		}
	}
}
