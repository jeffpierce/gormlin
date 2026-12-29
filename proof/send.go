package message

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var counts = syscall.NewLazyDLL("kernel32.dll").NewProc("GetProcessIoCounters")

func readBytes() uint64 {
	var c [6]uint64
	if ok, _, e := counts.Call(^uintptr(0), uintptr(unsafe.Pointer(&c[0]))); ok == 0 {
		panic(e)
	}
	return c[3]
}
func proofID(i int) seam.OpaqueID { return seam.OpaqueID(fmt.Sprintf("%032x", i)) }
func proofHistory() []seam.TranscriptEntry {
	list := make([]seam.TranscriptEntry, 10)
	for i := range list {
		r := seam.TextContent("prior response")
		list[i] = seam.TranscriptEntry{MessageID: proofID(810000 + i), OperationID: proofID(740301 + i), MessageGeneration: 1, ConversationGeneration: i + 1, Input: seam.TextContent("prior input"), Response: &r, ReceiptID: proofID(750301 + i), Outcome: seam.OutcomeCompleted, CreatedAt: time.Now().Add(time.Duration(i-10) * time.Minute)}
	}
	return list
}
func Proof(rt *goalruntime.Runtime, s *goals.Store) {
	<-time.After(181 * time.Second)
	startup := readBytes()
	f, err := os.Create(os.Getenv("GOAL_PROOF"))
	if err != nil {
		panic(err)
	}
	defer f.Close()
	fmt.Fprintln(f, "startup_read_bytes", startup, s.ProofTable())
	ctx := context.Background()
	store := newFakeStore()
	id := proofID(1001)
	store.seed(seam.Conversation{ConversationID: id, HeadID: seam.NewOpaqueID(), Generation: 11, StandingAgentID: seam.StandingAgentID})
	done := make(chan seam.OpaqueID, 1)
	var history, matched int
	adapter := &fakeAdapter{bindingID: testBindingID, behavior: func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		history = len(req.History.Entries)
		matched = len(req.HostGoalControlHistory[proofID(740301)])
		e := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, e
	}}
	a := New(Config{Adapters: map[seam.OpaqueID]seam.ProviderAdapter{testBindingID: adapter}, Resolvers: map[seam.OpaqueID]seam.CredentialResolver{testBindingID: &fakeResolver{ref: "credential"}}, Catalog: Catalog{testBindingID: testBinding()}, Store: store, Classifier: fakeClassifier{}, ConfigRevision: seam.ConfigRevisionString("test-revision-1"), OnTerminal: func(op seam.OpaqueID) { done <- op }, GoalExecutions: rt, GoalContinuations: rt, GoalUsage: rt, Goals: rt})
	defer a.Close()
	for i := 1; i <= 20; i++ {
		tr, _ := store.LoadTranscript(ctx, id)
		cmd := newTestCommand(id, tr.Conversation.HeadID, tr.Conversation.Generation)
		cmd.Origin = &seam.AcceptedOrigin{Kind: "local-gui"}
		cmd.Origin.Endpoint = seam.SurfaceEndpoint{PrincipalID: "proof", EndpointID: "endpoint"}
		cmd.Origin.AttachmentID = "attachment"
		cmd.Origin.AttachmentRevision = 1
		cmd.Origin.ConversationID = id
		sink := &fakeSink{}
		before := readBytes()
		start := time.Now()
		_, err := a.Send(ctx, cmd, sink)
		if err == nil {
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				err = fmt.Errorf("timeout")
			}
		}
		delta := readBytes() - before
		_, _, _, errors := sink.snapshot()
		fmt.Fprintf(f, "send=%d bytes=%d us=%d calls=%d prior=%d matched=%d committed=%d err=%v errors=%v\n", i, delta, time.Since(start).Microseconds(), adapter.callCount(), history, matched, len(store.completedResults), err, errors)
		if err != nil {
			break
		}
	}
	before := readBytes()
	start := time.Now()
	p, err := rt.ReadGoal(ctx, seam.GoalReadQuery{PrincipalID: "proof", StandingAgentID: seam.StandingAgentID, Projection: seam.GoalReadCurrent, Limit: 25})
	fmt.Fprintf(f, "goal_read bytes=%d us=%d goals=%d more=%t err=%v\n", readBytes()-before, time.Since(start).Microseconds(), len(p.Goals), p.NextCursor != "", err)
}
