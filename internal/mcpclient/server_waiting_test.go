package mcpclient

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// parkRecorder stands in for the operation's park: it records when the call
// starts and stops reading as waiting on the person.
type parkRecorder struct {
	mu     sync.Mutex
	events []string
}

func (p *parkRecorder) add(event string) {
	p.mu.Lock()
	p.events = append(p.events, event)
	p.mu.Unlock()
}

func (p *parkRecorder) seen() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.events, ",")
}

func (p *parkRecorder) waitFor(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for p.seen() != want && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if got := p.seen(); got != want {
		t.Fatalf("waiting-on-the-person events = %q, want %q", got, want)
	}
}

func withPark(ctx context.Context, recorder *parkRecorder) context.Context {
	execution := tools.ExecutionContextFrom(ctx)
	execution.ParkForOperator = func(_ context.Context, callID string) (func(context.Context) error, error) {
		recorder.add("park:" + callID)
		return func(context.Context) error { recorder.add("resume:" + callID); return nil }, nil
	}
	return tools.WithExecutionContext(ctx, execution)
}

func TestOpenQuestionReadsAsWaitingOnThePersonUntilItEnds(t *testing.T) {
	for _, protocol := range []string{modernProtocol, legacyProtocol} {
		for _, end := range []string{"answered", "declined", "dismissed", "stopped"} {
			t.Run(protocol+"/"+end, func(t *testing.T) {
				h := newHarness(t, fakeServerSetup{versions: []string{protocol}, tools: askingTools(nil, nil)}, "")
				recorder := &parkRecorder{}
				ctx, stop := context.WithCancel(context.Background())
				defer stop()
				done := h.callAsync(withPark(callContext(ctx, "conversation-1", "operation-1", "tool-call-1", ""), recorder), "profile")
				q := h.waitQuestion()
				recorder.waitFor(t, "park:tool-call-1")
				answer := askuser.Answer{QuestionID: q.ID, CommandID: "end"}
				switch end {
				case "answered":
					answer.Outcome = askuser.OutcomeSubmitted
					answer.Values = map[string]askuser.FieldValue{"name": {Text: ptr("Ada")}}
				case "declined":
					answer.Outcome = askuser.OutcomeDeclined
				case "dismissed":
					answer.Outcome = askuser.OutcomeDismissed
				}
				if end == "stopped" {
					stop()
				} else if _, err := h.questions.Answer(answer); err != nil {
					t.Fatal(err)
				}
				outcome := waitCall(t, done)
				if (end == "stopped") != (outcome.err != nil) {
					t.Fatalf("call = %q, %v", text(outcome.result), outcome.err)
				}
				recorder.waitFor(t, "park:tool-call-1,resume:tool-call-1")
			})
		}
	}
}
