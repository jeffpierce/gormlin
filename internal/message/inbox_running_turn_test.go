package message

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// primeInbox is Prime's chat over the real conversation store, with a provider
// the test answers for. answer gets the number of the request, from 1.
type primeInbox struct {
	t        *testing.T
	a        *Authority
	store    *conversation.Store
	prime    seam.ConversationCoordinate
	coord    seam.AttachmentCoordinate
	choice   seam.RouteModelCoordinate
	producer *conversation.WorkProducer
	calls    atomic.Int32
	terminal chan seam.OpaqueID
}

func newPrimeInbox(t *testing.T, wrap func(*primeInbox) boundaryStopStore, answer func(*primeInbox, int32, seam.DispatchRequest) (seam.DispatchOutcome, error)) *primeInbox {
	t.Helper()
	ctx, root := context.Background(), t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := conversation.NewStore(h, nil)
	if err = store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	endpoint, err := store.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		t.Fatal(err)
	}
	store.SetCurrentEndpoint(endpoint)
	made, err := store.NewConversation(ctx, seam.NewConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, Title: "Main"})
	if err != nil {
		t.Fatal(err)
	}
	prime := made.Conversation
	if prime.StandingAgentID != seam.StandingAgentID {
		t.Fatalf("the chat belongs to %s, want Prime", prime.StandingAgentID)
	}
	r := &primeInbox{t: t, store: store, prime: prime, terminal: make(chan seam.OpaqueID, 8),
		coord: seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: made.Attachment.AttachmentID,
			AttachmentRevision: made.Attachment.Revision, ConversationID: prime.ConversationID}}
	r.producer, err = store.NewWorkProducer(ctx, seam.WorkProducerIdentity{Kind: "test.job", ResourceID: seam.NewOpaqueID(), PrincipalID: endpoint.PrincipalID,
		StandingAgentID: prime.StandingAgentID, ConversationID: prime.ConversationID}, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	choice, providers := routedTestProvider(t, ctx, &fakeAdapter{behavior: func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if err := req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{}); err != nil {
			return seam.DispatchOutcome{}, err
		}
		out, err := answer(r, r.calls.Add(1), req)
		if err == nil && out.StopReason != seam.StopReasonToolUse {
			err = sink.Emit(seam.StreamEvent{EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
		}
		return out, err
	}})
	r.choice = choice
	registry := tools.NewRegistry()
	tools.RegisterClock(registry)
	metadata := seam.UsageBindingMetadata{VendorID: "anthropic", BillingLaneID: string(choice.BillingLaneID), IntendedClass: providerconfig.BillingMeteredAPI}
	config := Config{Runtime: providers, Store: store, Journal: store, LiveControls: store, UsageStore: &goalAdmissionUsage{views: map[seam.OpaqueID]*seam.UsageAttemptView{}}, Classifier: fakeClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1),
		ReadRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			return choice, metadata, nil
		},
		Tools: registry, Logger: slog.New(slog.NewTextHandler(t.Output(), nil)), OnTerminal: func(id seam.OpaqueID) { r.terminal <- id }}
	if wrap != nil {
		wrapped := wrap(r)
		config.Store, config.Journal, config.LiveControls = wrapped, wrapped, wrapped
	}
	r.a = New(config)
	t.Cleanup(r.a.Close)
	return r
}

func (r *primeInbox) send(text string) {
	r.t.Helper()
	if _, err := r.a.SubmitInbox(context.Background(), seam.InboxSubmit{AttachmentCoordinate: r.coord, ItemID: seam.NewOpaqueID(),
		Content: seam.TextContent(text), Mode: "accumulate", RouteModel: &r.choice.RouteModelIntent}); err != nil {
		r.t.Fatal(err)
	}
}

// finishJob queues a job result, as a job does that ends while Prime works.
func (r *primeInbox) finishJob(text string) seam.OpaqueID {
	wake, err := r.store.AdmitInboxWake(context.Background(), r.producer, seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, Source: r.prime, Destination: r.prime,
		ExpectedConfigRevision: 1, Input: seam.TextContent(text), InboxOrigin: seam.InboxOriginJob, InboxSourceRef: "job build", RouteModel: &r.choice})
	if err != nil {
		r.t.Error(err)
	}
	return wake.WorkOriginID
}

func (r *primeInbox) turnEnds(what string) {
	r.t.Helper()
	select {
	case <-r.terminal:
	case <-time.After(10 * time.Second):
		r.t.Fatalf("%s did not end", what)
	}
}

func clockRound() seam.DispatchOutcome {
	call := tools.ClockCall("call-1")
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonToolUse,
		ToolCalls: []seam.ToolCall{{ID: seam.OpaqueID(call.ID), Name: call.Name, Arguments: call.Arguments}}}
}

func endOfTurn() seam.DispatchOutcome {
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonEndTurn}
}

// carried counts text in what a request says now and in its history.
func carried(t *testing.T, req seam.DispatchRequest, text string) (now, history int) {
	if req.WorkingTurns != nil {
		for _, turn := range req.WorkingTurns.Turns {
			for _, block := range turn.Content.Blocks {
				now += strings.Count(block.Text, text)
			}
		}
	}
	for _, entry := range req.History.Entries {
		raw, err := json.Marshal([]any{entry.Input, entry.WorkingTurns})
		if err != nil {
			t.Error(err)
		}
		history += strings.Count(string(raw), text)
	}
	return now, history
}

// A job result that arrives while Prime's turn runs is in that same turn's next
// request, after the tool call, and does not start a second turn.
func TestJobResultReachesPrimeAtTheNextToolBoundary(t *testing.T) {
	r := newPrimeInbox(t, nil, func(r *primeInbox, call int32, req seam.DispatchRequest) (seam.DispatchOutcome, error) {
		switch call {
		case 1:
			r.finishJob("the build passed")
			return clockRound(), nil
		case 2:
			if now, _ := carried(r.t, req, "the build passed"); now != 1 {
				r.t.Errorf("the turn's next request carries the job result %d times, want once", now)
			}
		}
		return endOfTurn(), nil
	})
	r.send("work on it")
	r.turnEnds("the turn")
	if left, err := r.store.PrepareInboxStart(context.Background(), r.prime.ConversationID); err != nil || len(left) != 0 {
		t.Fatalf("%d items were left to start a second turn: %v", len(left), err)
	}
	r.a.Close()
	if got := r.calls.Load(); got != 2 {
		t.Fatalf("the provider got %d requests, want the one turn's 2", got)
	}
}
