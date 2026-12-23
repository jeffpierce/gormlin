package message

import (
	"context"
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

// A job result that arrives while Prime's turn runs is in that same turn's next
// request, after the tool call, and does not start a second turn.
func TestJobResultReachesPrimeAtTheNextToolBoundary(t *testing.T) {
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
	producer, err := store.NewWorkProducer(ctx, seam.WorkProducerIdentity{Kind: "test.job", ResourceID: seam.NewOpaqueID(), PrincipalID: endpoint.PrincipalID,
		StandingAgentID: prime.StandingAgentID, ConversationID: prime.ConversationID}, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}

	var choice seam.RouteModelCoordinate
	var calls atomic.Int32
	second := make(chan string, 1)
	choice, providers := routedTestProvider(t, ctx, &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		switch calls.Add(1) {
		case 1:
			if _, err := store.AdmitInboxWake(ctx, producer, seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, Source: prime, Destination: prime,
				ExpectedConfigRevision: 1, Input: seam.TextContent("the build passed"), InboxOrigin: seam.InboxOriginJob, InboxSourceRef: "job build", RouteModel: &choice}); err != nil {
				t.Error(err)
			}
			call := tools.ClockCall("call-1")
			return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonToolUse, ToolCalls: []seam.ToolCall{{ID: seam.OpaqueID(call.ID), Name: call.Name, Arguments: call.Arguments}}}, nil
		case 2:
			var text strings.Builder
			if req.WorkingTurns != nil {
				for _, turn := range req.WorkingTurns.Turns {
					for _, block := range turn.Content.Blocks {
						text.WriteString(block.Text + "\n")
					}
				}
			}
			second <- text.String()
		}
		err := sink.Emit(seam.StreamEvent{EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonEndTurn}, err
	}})
	registry := tools.NewRegistry()
	tools.RegisterClock(registry)
	metadata := seam.UsageBindingMetadata{VendorID: "anthropic", BillingLaneID: string(choice.BillingLaneID), IntendedClass: providerconfig.BillingMeteredAPI}
	terminal := make(chan seam.OpaqueID, 8)
	a := New(Config{Runtime: providers, Store: store, Journal: store, LiveControls: store, UsageStore: &goalAdmissionUsage{views: map[seam.OpaqueID]*seam.UsageAttemptView{}}, Classifier: fakeClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1),
		ReadRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			return choice, metadata, nil
		},
		Tools: registry, Logger: slog.New(slog.NewTextHandler(t.Output(), nil)), OnTerminal: func(id seam.OpaqueID) { terminal <- id }})
	t.Cleanup(a.Close)
	if _, err = a.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: made.Attachment.AttachmentID,
		AttachmentRevision: made.Attachment.Revision, ConversationID: prime.ConversationID}, ItemID: seam.NewOpaqueID(), Content: seam.TextContent("work on it"),
		Mode: "accumulate", RouteModel: &choice.RouteModelIntent}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-second:
		if strings.Count(got, "the build passed") != 1 {
			t.Fatalf("the turn's next request carries the job result %d times, want once:\n%s", strings.Count(got, "the build passed"), got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the turn never reached its second request")
	}
	select {
	case <-terminal:
	case <-time.After(10 * time.Second):
		t.Fatal("the turn did not end")
	}
	if left, err := store.ListPendingInboxForConversation(ctx, prime.ConversationID, ""); err != nil || len(left) != 0 {
		t.Fatalf("%d items were left to start a second turn: %v", len(left), err)
	}
	a.Close()
	if got := calls.Load(); got != 2 {
		t.Fatalf("the provider got %d requests, want the one turn's 2", got)
	}
}
