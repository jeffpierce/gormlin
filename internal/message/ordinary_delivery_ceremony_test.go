package message

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type mismatchedWorkingJournal struct{ *fakeStore }

func (j *mismatchedWorkingJournal) AppendWorkingTurns(_ context.Context, request seam.WorkingTurnAppend) (uint64, error) {
	return request.ExpectedRevision + 9, nil
}

func TestOrdinaryAppendKeepsTurnWhenJournalRevisionDiffers(t *testing.T) {
	journal := &mismatchedWorkingJournal{fakeStore: newFakeStore()}
	a := &Authority{store: journal, log: slog.New(slog.NewTextHandler(io.Discard, nil)), live: &liveControlOwner{invocations: map[seam.OpaqueID]*liveInvocation{}}}
	working := &seam.WorkingTurnSequence{Revision: 4, Turns: []seam.WorkingTurn{{Role: seam.WorkingTurnUser, Content: seam.TextContent("user")}}}
	job := &dispatchJob{op: &opState{operationID: "operation"}, binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary}}

	err := a.ordinaryRecordRound(context.Background(), job, working, seam.TextContent("assistant").Blocks)
	if err != nil {
		t.Fatalf("successful durable append was refused: %v", err)
	}
	if len(working.Turns) != 2 || working.Turns[1].Sequence != 1 || working.Revision != 13 {
		t.Fatalf("durable append not reflected in working state: revision=%d turns=%+v", working.Revision, working.Turns)
	}
}
