package message

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A turn the operator stopped does not get a continuation turn: the agent
// must not resume speaking against an explicit Stop (gormlin_bugs:427).
func TestControlledCompactionContinuationSkipsStoppedTurn(t *testing.T) {
	rig := newContinuationRig(t)
	rig.op.cancelRequested = true
	rig.op.cancellationCause = CancellationCauseOperatorStop
	rig.authority.continueAfterControlledCompaction(context.Background(), rig.op, seam.OutcomeCancelled, rig.result)
	if admitted := rig.journal.admitted(); len(admitted) != 0 {
		t.Fatalf("a stopped turn started %d continuation turns", len(admitted))
	}
	record, ok := rig.logs.find("message: controlled compaction continuation skipped")
	if !ok {
		t.Fatal("no skipped receipt was logged")
	}
	if record["decision"] != compactionCancelled {
		t.Fatalf("skipped receipt is wrong: %+v", record)
	}
	if record["command_id"] != "command-1" {
		t.Fatalf("skipped receipt names no command: %+v", record)
	}
}

// A turn the host is shutting down does not get one either: the host starts
// no new turn while it is closing.
func TestControlledCompactionContinuationSkipsClosingHost(t *testing.T) {
	rig := newContinuationRig(t)
	rig.authority.mu.Lock()
	rig.authority.closing = true
	rig.authority.mu.Unlock()
	rig.authority.continueAfterControlledCompaction(context.Background(), rig.op, seam.OutcomeCompleted, rig.result)
	if admitted := rig.journal.admitted(); len(admitted) != 0 {
		t.Fatalf("a closing host started %d continuation turns", len(admitted))
	}
	if _, ok := rig.logs.find("message: controlled compaction continuation skipped"); !ok {
		t.Fatal("no skipped receipt was logged")
	}
}

// A recovery pass that commits the compaction gives the chat the same turn the
// operation's own closeout would have given it.
func TestRecoveredCompactionStartsContinuationTurn(t *testing.T) {
	rig := newContinuationRig(t)
	rig.authority.noteControlledCompactionRoute(rig.op, rig.result.CommandID)
	rig.authority.ContinueRecoveredCompactions(context.Background(), []seam.ContextRollover{rig.result})
	admitted := rig.journal.admitted()
	if len(admitted) != 1 {
		t.Fatalf("the recovery pass started %d continuation turns, want 1", len(admitted))
	}
	if admitted[0].provenance == nil || admitted[0].provenance.Kind != seam.TranscriptSourceAutomated {
		t.Fatalf("the recovered continuation is not host-authored: %+v", admitted[0].provenance)
	}
	record, ok := rig.logs.find("message: controlled compaction continuation decided")
	if !ok {
		t.Fatal("no continuation receipt was logged")
	}
	if record["decision"] != compactionContinued {
		t.Fatalf("continuation receipt is wrong: %+v", record)
	}
}

// The recovery pass that finishes the same command again starts no second turn.
func TestRecoveredCompactionRunsOncePerCommand(t *testing.T) {
	rig := newContinuationRig(t)
	rig.authority.noteControlledCompactionRoute(rig.op, rig.result.CommandID)
	rig.authority.ContinueRecoveredCompactions(context.Background(), []seam.ContextRollover{rig.result})
	rig.authority.ContinueRecoveredCompactions(context.Background(), []seam.ContextRollover{rig.result})
	if admitted := rig.journal.admitted(); len(admitted) != 1 {
		t.Fatalf("one command started %d continuation turns, want 1", len(admitted))
	}
}

// A compaction whose turn the operator stopped gets no turn when the recovery
// pass commits it later: the stop still holds.
func TestRecoveredCompactionSkipsStoppedTurn(t *testing.T) {
	rig := newContinuationRig(t)
	rig.authority.noteControlledCompactionRoute(rig.op, rig.result.CommandID)
	rig.authority.noteControlledContinuationStopped(rig.result.CommandID)
	rig.authority.ContinueRecoveredCompactions(context.Background(), []seam.ContextRollover{rig.result})
	if admitted := rig.journal.admitted(); len(admitted) != 0 {
		t.Fatalf("a recovered stopped compaction started %d continuation turns", len(admitted))
	}
	record, ok := rig.logs.find("message: controlled compaction continuation skipped")
	if !ok {
		t.Fatal("no skipped receipt was logged")
	}
	if record["decision"] != compactionCancelled {
		t.Fatalf("skipped receipt is wrong: %+v", record)
	}
}

// A successor conversation is a work invocation's own handoff: its executor
// continues it, so this chat gets no continuation turn.
func TestRecoveredSuccessorCompactionStartsNothing(t *testing.T) {
	rig := newContinuationRig(t)
	successor := seam.ConversationCoordinate{ConversationID: "successor-1", HeadID: "head-2", Generation: 1}
	result := rig.result
	result.Successor = &successor
	rig.authority.noteControlledCompactionRoute(rig.op, result.CommandID)
	rig.authority.ContinueRecoveredCompactions(context.Background(), []seam.ContextRollover{result})
	if admitted := rig.journal.admitted(); len(admitted) != 0 {
		t.Fatalf("a successor rollover started %d continuation turns", len(admitted))
	}
}
