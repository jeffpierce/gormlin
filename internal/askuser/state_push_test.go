package askuser

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type countingSink struct{ moved atomic.Int32 }

func (c *countingSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic == seam.StateTopicAskUserPending {
		c.moved.Add(1)
	}
}

// A question opening and the operator answering it each move the pending list the page reads.
func TestPendingListChangesArePushed(t *testing.T) {
	service := New()
	sink := &countingSink{}
	service.SetStateChangeSink(sink)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		_, _ = service.Wait(ctx, Identity{ConversationID: "c", OperationID: "o", ToolCallID: "t"}, Request{Question: "Which?", Options: []Option{{Label: "A"}, {Label: "B"}}})
		close(done)
	}()
	q := waitForQuestion(t, service)
	if sink.moved.Load() != 1 {
		t.Fatalf("pushes after the question opened = %d, want 1", sink.moved.Load())
	}
	if _, err := service.Answer(Answer{QuestionID: q.ID, CommandID: "cmd", Outcome: OutcomeSelected, Selected: []int{0}}); err != nil {
		t.Fatal(err)
	}
	<-done
	if sink.moved.Load() != 2 {
		t.Fatalf("pushes after the answer = %d, want 2", sink.moved.Load())
	}
}
