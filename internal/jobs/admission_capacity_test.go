package jobs

import (
	"context"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCommandAdmissionBeyondFormerActiveLimit(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	for i := 0; i < 20; i++ {
		intent := seam.JobStartIntent{Producer: seam.JobProducer{OperationID: seam.OpaqueID(fmt.Sprintf("op-%d", i)), ToolCallID: seam.OpaqueID(fmt.Sprintf("call-%d", i)), HostID: "host"}}
		if _, err = s.Admit(context.Background(), intent); err != nil {
			t.Fatalf("admit %d: %v", i, err)
		}
	}
	page, err := s.List(context.Background(), seam.JobListQuery{HostID: "host", Limit: 100})
	if err != nil || len(page.Jobs) != 20 {
		t.Fatalf("jobs=%d err=%v", len(page.Jobs), err)
	}
}

func TestCancelReplayRejectsChangedContent(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	admission, err := s.Admit(context.Background(), seam.JobStartIntent{Producer: seam.JobProducer{OperationID: "op", ToolCallID: "call"}})
	if err != nil {
		t.Fatal(err)
	}
	command := seam.JobCancelCommand{JobTarget: admission.Job.JobTarget, CommandID: "cancel", ExpectedRevision: 1}
	first, err := s.AdmitCancel(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := s.AdmitCancel(context.Background(), command)
	if err != nil || !replay.Replayed || replay.Action.Receipt.ReceiptID != first.Action.Receipt.ReceiptID {
		t.Fatalf("replay=%+v err=%v", replay, err)
	}
	command.ExpectedRevision++
	if _, err = s.AdmitCancel(context.Background(), command); err == nil {
		t.Fatal("changed command was accepted")
	}
}
