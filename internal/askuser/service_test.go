package askuser

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func waitForQuestion(t *testing.T, service *Service, principal seam.OpaqueID) Question {
	t.Helper()
	for range 200 {
		if pending := service.Pending(principal); len(pending) > 0 {
			return pending[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("question did not become pending")
	return Question{}
}

func TestQuestionWaitSelectedAndExactAnswerReplay(t *testing.T) {
	service := New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	identity := Identity{PrincipalID: "operator", ConversationID: "conversation", OperationID: "operation", ToolCallID: "call"}
	request := Request{Question: "Which approach?", Options: []Option{{Label: "First"}, {Label: "Second"}}}
	done := make(chan Reply, 1)
	go func() { reply, _ := service.Wait(ctx, identity, request); done <- reply }()
	q := waitForQuestion(t, service, "operator")
	if len(service.Pending("someone-else")) != 0 || q.Question != request.Question || len(q.Options) != 2 {
		t.Fatalf("pending question = %+v", q)
	}
	answer := Answer{QuestionID: q.ID, CommandID: "answer-1", Outcome: OutcomeSelected, Selected: []int{1}}
	result, err := service.Answer("operator", answer)
	if err != nil || result.Outcome != OutcomeSelected || len(result.Labels) != 1 || result.Labels[0] != "Second" {
		t.Fatalf("answer = %+v, %v", result, err)
	}
	if replay, err := service.Answer("operator", answer); err != nil || replay.CommandID != result.CommandID {
		t.Fatalf("exact answer retry = %+v, %v", replay, err)
	}
	changed := answer
	changed.Selected = []int{0}
	if _, err := service.Answer("operator", changed); err == nil {
		t.Fatal("changed answer under one command ID was replayed")
	}
	select {
	case delivered := <-done:
		if delivered.Outcome != OutcomeSelected || delivered.CommandID != "answer-1" {
			t.Fatalf("tool reply = %+v", delivered)
		}
	case <-time.After(time.Second):
		t.Fatal("answered tool call did not resume")
	}
	if len(service.Pending("operator")) != 0 {
		t.Fatal("answered question remains pending")
	}
}

func TestQuestionTypedDismissedAndInterruptedAreDistinct(t *testing.T) {
	for _, outcome := range []string{OutcomeTyped, OutcomeDismissed, OutcomeInterrupted} {
		t.Run(outcome, func(t *testing.T) {
			service := New()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan Reply, 1)
			go func() {
				reply, _ := service.Wait(ctx, Identity{PrincipalID: "operator", ConversationID: "conversation", OperationID: "operation", ToolCallID: "call"},
					Request{Question: "What now?", Options: []Option{{Label: "One"}, {Label: "Two"}}})
				done <- reply
			}()
			q := waitForQuestion(t, service, "operator")
			if outcome == OutcomeInterrupted {
				cancel()
			} else {
				answer := Answer{QuestionID: q.ID, CommandID: "answer", Outcome: outcome}
				if outcome == OutcomeTyped {
					answer.Text = "My own answer"
				}
				if _, err := service.Answer("operator", answer); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case reply := <-done:
				if reply.Outcome != outcome || (outcome == OutcomeTyped && reply.Text != "My own answer") {
					t.Fatalf("reply = %+v, want %s", reply, outcome)
				}
			case <-time.After(time.Second):
				t.Fatal("question did not settle")
			}
		})
	}
}
