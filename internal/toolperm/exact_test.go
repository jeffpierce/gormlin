package toolperm_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

func exactPending(t *testing.T, service *askuser.Service) askuser.Question {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if questions := service.Pending(); len(questions) > 0 {
			return questions[0]
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no exact approval question")
	return askuser.Question{}
}

func TestExactApprovalIsOperatorOnlyAndSingleUse(t *testing.T) {
	service, config := askuser.New(), &fakeConfig{}
	authority, err := toolperm.New(toolperm.Deps{Security: config.read, Questions: service, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	id := askuser.Identity{ConversationID: "conv", OperationID: "op", ToolCallID: "call"}
	effect := toolperm.ExactEffect{Kind: toolperm.ExactSend, Connector: "reviewed-connector", Account: "operator@example.test", Tool: "send", SchemaVersion: "1", Recipients: []string{"To: target@example.test"}, Content: "final body\n<script>not rendered</script>"}
	recheck := func(context.Context) error { return nil }
	result := make(chan error, 1)
	go func() { result <- authority.ApproveExactly(ctx, id, effect, recheck) }()
	q := exactPending(t, service)
	if q.ExactEffect == "" || !strings.Contains(q.ExactEffect, "target@example.test") || !strings.Contains(q.ExactEffect, "final body") {
		t.Fatalf("question does not display the exact effect: %+v", q)
	}
	if remote := service.PendingForRemote(); len(remote) != 0 {
		t.Fatalf("remote reads exact effect: %+v", remote)
	}
	if err := authority.ApproveExactly(ctx, id, effect, recheck); err == nil {
		t.Fatal("same call joined an already waiting approval")
	}
	changed := effect
	changed.Recipients = []string{"To: other@example.test"}
	if err := authority.ApproveExactly(ctx, id, changed, recheck); err == nil {
		t.Fatal("changed recipient joined an already waiting approval")
	}
	answer := askuser.Answer{QuestionID: q.ID, CommandID: "approve", Outcome: askuser.OutcomeSelected, Selected: []int{0}}
	if _, err := service.AnswerFromRemote(answer); err == nil {
		t.Fatal("remote approved an exact effect")
	}
	if _, err := service.Answer(askuser.Answer{QuestionID: q.ID, CommandID: "typed", Outcome: askuser.OutcomeTyped, Text: "allow always"}); err == nil {
		t.Fatal("typed approval accepted")
	}
	if ack, err := service.Answer(answer); err != nil || len(ack.Selected) != 0 || len(ack.Labels) != 0 {
		t.Fatalf("answer receipt did not keep the decision private: %+v, %v", ack, err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := authority.ApproveExactly(ctx, id, effect, recheck); err == nil {
		t.Fatal("approval replayed")
	}
	effect.Content = "different body"
	if err := authority.ApproveExactly(ctx, id, effect, recheck); err == nil {
		t.Fatal("changed effect reused approval")
	}
	if len(config.security.Permissions) != 0 {
		t.Fatal("created a standing grant")
	}
}

func TestExactApprovalRechecksAfterAnswer(t *testing.T) {
	service, config := askuser.New(), &fakeConfig{}
	authority, err := toolperm.New(toolperm.Deps{Security: config.read, Questions: service, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	id := askuser.Identity{ConversationID: "conv", OperationID: "op", ToolCallID: "call"}
	effect := toolperm.ExactEffect{Kind: toolperm.ExactDelete, Paths: []string{"/outside/first path", "/outside/second"}}
	recheckErr := errors.New("permission was taken back")
	result := make(chan error, 1)
	go func() {
		result <- authority.ApproveExactly(ctx, id, effect, func(context.Context) error { return recheckErr })
	}()
	q := exactPending(t, service)
	if _, err := service.Answer(askuser.Answer{QuestionID: q.ID, CommandID: "approve", Outcome: askuser.OutcomeSelected, Selected: []int{0}}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, recheckErr) {
		t.Fatalf("want recheck refusal, got %v", err)
	}
	if err := authority.ApproveExactly(ctx, id, effect, func(context.Context) error { return nil }); err == nil {
		t.Fatal("revoked approval could be rerun")
	}
}

func TestExactApprovalRefusesUndisplayableEffect(t *testing.T) {
	service, config := askuser.New(), &fakeConfig{}
	authority, err := toolperm.New(toolperm.Deps{Security: config.read, Questions: service, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	id := askuser.Identity{ConversationID: "conv", OperationID: "op", ToolCallID: "call"}
	effect := toolperm.ExactEffect{Kind: toolperm.ExactDelete, Paths: []string{"/" + strings.Repeat("a", askuser.MaxExactEffectBytes)}}
	if err := authority.ApproveExactly(context.Background(), id, effect, func(context.Context) error {
		t.Fatal("cannot dispatch a partly displayed effect")
		return nil
	}); err == nil || !strings.HasPrefix(err.Error(), "ERR-EXACT-APPROVAL-DISPLAY:") {
		t.Fatalf("want typed refusal, got %v", err)
	}
	if len(service.Pending()) != 0 {
		t.Fatal("opened a truncated approval")
	}
}
