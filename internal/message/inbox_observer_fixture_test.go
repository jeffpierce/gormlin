package message

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// These observers execute the production authority, tool registry, journal,
// object store and SQLite accounting. Only the provider is controlled; this is
// module evidence, never a packaged/operator or paid-provider witness.
type inboxObserverAdapter struct {
	run func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error)
}

func (*inboxObserverAdapter) BindingID() seam.OpaqueID { return testBindingID }
func (*inboxObserverAdapter) SupportsImageInput() bool { return true }
func (a *inboxObserverAdapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if err := req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	if err := req.UsageObserver.(seam.UsageDispatchObserver).DispatchStarted(ctx, time.Now().UTC()); err != nil {
		return seam.DispatchOutcome{}, err
	}
	return a.run(ctx, req, sink)
}

type inboxObserverFixture struct {
	config       Config
	a            *Authority
	store        *conversation.Store
	ledger       *ledger.Ledger
	coord        seam.AttachmentCoordinate
	conversation seam.ConversationCoordinate
	done         chan seam.OpaqueID
	objects      objects.Store
}

func newInboxObserver(t *testing.T, registry *tools.Registry, run func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error)) *inboxObserverFixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	l, err := ledger.Open(ctx, filepath.Join(root, "observer.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store := conversation.NewStore(l, nil)
	route, err := store.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := store.OpenEndpoint(ctx, "controlled-inbox-observer")
	if err != nil {
		t.Fatal(err)
	}
	opened, err := store.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, ConversationID: route.Target.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	coord := seam.AttachmentCoordinate{Endpoint: endpoint, ConversationID: route.Target.ConversationID, AttachmentID: opened.Attachment.AttachmentID, AttachmentRevision: opened.Attachment.Revision}
	provider := &inboxObserverAdapter{run: run}
	done := make(chan seam.OpaqueID, 16)
	objectStore := objects.Store{Root: filepath.Join(root, "objects")}
	config := Config{Store: store, Journal: store, LiveControls: store, UsageStore: usage.NewStore(l, nil), Tools: registry, ImageObjects: objectStore,
		Adapters: map[seam.OpaqueID]seam.ProviderAdapter{testBindingID: provider}, Resolvers: map[seam.OpaqueID]seam.CredentialResolver{testBindingID: &fakeResolver{ref: "controlled-observer-only"}},
		Catalog: Catalog{testBindingID: testBinding()}, UsageMetadata: map[seam.OpaqueID]seam.UsageBindingMetadata{testBindingID: {VendorID: "anthropic", BillingLaneID: "controlled-observer-only", IntendedClass: "subscription"}},
		Classifier: fakeClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1), MaxTokens: 1024, ReasoningEffort: "high", OnTerminal: func(id seam.OpaqueID) { done <- id }}
	a := New(config)
	t.Cleanup(a.Close)
	return &inboxObserverFixture{config: config, a: a, store: store, ledger: l, coord: coord, conversation: route.Target, done: done, objects: objectStore}
}
func (f *inboxObserverFixture) start(t *testing.T) seam.Accepted {
	t.Helper()
	cmd := newTestCommand(f.conversation.ConversationID, f.conversation.HeadID, f.conversation.Generation)
	cmd.Origin = &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: f.coord}
	accepted, err := f.a.Send(context.Background(), cmd, &fakeSink{})
	if err != nil || accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("start: %+v %v", accepted, err)
	}
	return accepted
}
func (f *inboxObserverFixture) submit(t *testing.T, id string, content seam.Content, interrupt bool) seam.InboxItem {
	t.Helper()
	mode := "accumulate"
	if interrupt {
		mode = "interrupt"
	}
	item, err := f.a.SubmitInbox(context.Background(), seam.InboxSubmit{AttachmentCoordinate: f.coord, ItemID: seam.OpaqueID(id), Content: content, Mode: mode})
	if err != nil || item.State != "pending" {
		t.Fatalf("submit %s: %+v %v", id, item, err)
	}
	return item
}
func inboxObserverText(sink seam.StreamSink, text string) error {
	content := seam.TextContent(text)
	return sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, Delta: &content})
}
func inboxObserverComplete() seam.DispatchOutcome {
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonEndTurn}
}
func awaitInboxSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("controlled host observation timed out")
	}
}
