package conversation

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// slowGoalCapture stands in for a step of acceptance that is slow for a
// reason outside the send (a lock another owner holds): each entry is
// reported, and the step returns only when released.
type slowGoalCapture struct {
	entries atomic.Int32
	entered chan time.Time
	release chan struct{}
}

func (g *slowGoalCapture) CaptureGoalExecution(context.Context, seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, error) {
	g.entries.Add(1)
	g.entered <- time.Now()
	<-g.release
	return seam.GoalExecutionCaptureReply{}, nil
}

func (g *slowGoalCapture) GoalExecutionForOperation(context.Context, seam.OpaqueID) (seam.GoalExecutionCaptureReply, error) {
	return seam.GoalExecutionCaptureReply{}, nil
}

type sendWaitResolver struct{}

func (sendWaitResolver) Reference() seam.CredentialReferenceID { return "credential" }
func (sendWaitResolver) Resolve(context.Context) (seam.CredentialHandle, error) {
	return stopWitnessCredential{}, nil
}

// sendWaitLog keeps every line and signals the watched messages.
type sendWaitLog struct {
	sink  *sendWaitSink
	attrs []slog.Attr
}

type sendWaitSink struct {
	mu    sync.Mutex
	lines []string
	watch map[string]chan string
}

func (sendWaitLog) Enabled(context.Context, slog.Level) bool { return true }
func (h sendWaitLog) WithGroup(string) slog.Handler          { return h }
func (h sendWaitLog) WithAttrs(attrs []slog.Attr) slog.Handler {
	return sendWaitLog{sink: h.sink, attrs: append(append([]slog.Attr(nil), h.attrs...), attrs...)}
}

func (h sendWaitLog) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Level.String() + " " + r.Message)
	for _, a := range h.attrs {
		fmt.Fprintf(&b, " %s=%v", a.Key, a.Value)
	}
	r.Attrs(func(a slog.Attr) bool { fmt.Fprintf(&b, " %s=%v", a.Key, a.Value); return true })
	h.sink.mu.Lock()
	h.sink.lines = append(h.sink.lines, b.String())
	ch := h.sink.watch[r.Message]
	h.sink.mu.Unlock()
	if ch != nil {
		select {
		case ch <- b.String():
		default:
		}
	}
	return nil
}

func (s *sendWaitSink) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.lines, "\n")
}

func awaitLine(t *testing.T, ch <-chan string, what string) string {
	t.Helper()
	select {
	case line := <-ch:
		return line
	case <-time.After(10 * time.Second):
		t.Fatalf("%s was not logged", what)
		return ""
	}
}

// An ordinary send starts its turn once and logs no inbox warning. Its
// acceptance is held for a second at one step: meanwhile the window's inbox
// list and work-count reads return without waiting on it and start nothing;
// the send is then accepted once, by the path that queued it, and the slow
// stage is named with its milliseconds.
func TestOrdinarySendStartsItsTurnOnceAndWindowReadsDoNotWait(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	endpoint := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: "principal"}
	live.mu.Lock()
	live.endpoints[endpoint.EndpointID] = &liveEndpoint{endpoint: endpoint}
	live.mu.Unlock()
	t.Cleanup(func() { live.mu.Lock(); delete(live.endpoints, endpoint.EndpointID); live.mu.Unlock() })
	attachment, err := openAttachment(ctx, endpoint, target.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	coord := seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: attachment.AttachmentID, AttachmentRevision: attachment.Revision, ConversationID: target.ConversationID}
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	sink := &sendWaitSink{watch: map[string]chan string{
		"unit.end":                         make(chan string, 16),
		"message: acceptance slow":         make(chan string, 4),
		"message: inbox next turn started": make(chan string, 4),
	}}
	goals := &slowGoalCapture{entered: make(chan time.Time, 4), release: make(chan struct{})}
	a := message.New(message.Config{Store: s, Journal: s, Adapters: map[seam.OpaqueID]seam.ProviderAdapter{"binding": &stopWitnessAdapter{}},
		Resolvers: map[seam.OpaqueID]seam.CredentialResolver{"binding": sendWaitResolver{}}, Catalog: message.Catalog{"binding": binding},
		Classifier: stopWitnessClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1), GoalExecutions: goals, Logger: slog.New(sendWaitLog{sink: sink})})
	t.Cleanup(a.Close)
	s.SetAgentActivityReader(a)
	released := false
	t.Cleanup(func() {
		if !released {
			close(goals.release)
		}
	})

	// The person sends: the message is queued and its turn is started by the
	// same path, once.
	if _, err = a.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: coord, ItemID: seam.NewOpaqueID(), Content: seam.TextContent("an ordinary message"), Mode: "accumulate", FallbackBinding: &binding}); err != nil {
		t.Fatal(err)
	}
	var enteredAt time.Time
	select {
	case enteredAt = <-goals.entered:
	case <-time.After(10 * time.Second):
		t.Fatalf("the send never reached acceptance:\n%s", sink.text())
	}

	// While the send is held, the window's reads answer without waiting on it.
	readStarted := time.Now()
	if _, err = s.ListInbox(ctx, coord); err != nil {
		t.Fatal(err)
	}
	counts, err := s.GlobalWorkCounts(ctx)
	readElapsed := time.Since(readStarted)
	if err != nil || counts.Running != 0 {
		t.Fatalf("work count during the held send = %+v, %v; the unaccepted send is not counted", counts, err)
	}
	t.Logf("inbox list and work-count reads during the held send: %s", readElapsed)

	time.Sleep(time.Until(enteredAt.Add(1100 * time.Millisecond)))
	close(goals.release)
	released = true
	slow := awaitLine(t, sink.watch["message: acceptance slow"], "the slow acceptance's stages")
	awaitLine(t, sink.watch["message: inbox next turn started"], "the turn's start")
	// The turn's one canonical event names it accepted. Its child units (the
	// provider attempt) end before it does, so skip them to reach the turn.
	accepted := awaitLine(t, sink.watch["unit.end"], "the turn's end event")
	for !strings.Contains(accepted, "unit_kind=message.turn") {
		accepted = awaitLine(t, sink.watch["unit.end"], "the turn's end event")
	}
	if !strings.Contains(accepted, "decision=accepted") {
		t.Fatalf("the turn's unit event is not the accepted turn: %s", accepted)
	}
	t.Logf("acceptance: %s\nstages: %s", accepted, slow)
	if n := goals.entries.Load(); n != 1 {
		t.Fatalf("acceptance ran %d times for one message", n)
	}
	if n := strings.Count(sink.text(), "unit_kind=message.turn"); n != 1 {
		t.Fatalf("the message was accepted %d times:\n%s", n, sink.text())
	}
	match := regexp.MustCompile(`goal_capture=(\d+)ms`).FindStringSubmatch(slow)
	if match == nil {
		t.Fatalf("the slow stage is not named: %s", slow)
	}
	if ms, _ := strconv.Atoi(match[1]); ms < 1000 {
		t.Fatalf("goal_capture=%dms, want the held second: %s", ms, slow)
	}
	for _, line := range strings.Split(sink.text(), "\n") {
		if strings.HasPrefix(line, "WARN message: inbox") {
			t.Fatalf("an ordinary send logged an inbox warning: %s\n%s", line, sink.text())
		}
	}
}
