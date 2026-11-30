package dag

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// syncBuilder is a log sink the real store's goroutines may write concurrently.
type syncBuilder struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuilder) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuilder) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// realCreateStore builds a real dag.Store over the fixture's homes, with a real
// configuration authority and conversation store, whose workspace resolver is
// resolve, and the command a GUI create sends. The same store runs the sweep.
func realCreateStore(t *testing.T, f *cleanupFixture, resolve func(ctx context.Context, conv seam.OpaqueID, rev uint64) (seam.AcceptedWorkspace, error)) (*Store, seam.DAGCreateCommand, *syncBuilder) {
	t.Helper()
	ctx := context.Background()
	logs := &syncBuilder{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	descriptor, ok := providerconfig.DefaultRegistry().Lookup(providerconfig.RouteTypeAnthropicAPIMessages)
	if !ok {
		t.Fatal("route descriptor unavailable")
	}
	root := t.TempDir()
	seed := config.Defaults().WithDataRoot(root)
	seed.Providers = &config.ProviderState{RouteGenerations: map[string]int{"route": 4}, Desired: providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion,
		Vendors:      []providerconfig.Vendor{{ID: descriptor.VendorID, Label: "Anthropic", Enabled: true}},
		Accounts:     []providerconfig.Account{{ID: "account", VendorID: descriptor.VendorID, Label: "Personal", Enabled: true}},
		BillingLanes: []providerconfig.BillingLane{{ID: "payer", IntendedClass: descriptor.IntendedBillingClass}},
		Credentials:  []providerconfig.CredentialReference{{ID: "credential", AccountID: "account", SourceID: "source", Enabled: true, Uses: []providerconfig.CredentialUse{{RouteID: "route", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, ExpectedCredentialClass: descriptor.CredentialClass}}}},
		Routes:       []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: descriptor.ID, CredentialID: "credential", BillingLaneID: "payer", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, Enabled: true}}}}
	authority, err := config.OpenAuthorityWithOptions(ctx, f.homes, seed, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { authority.Close() })
	conversations := conversation.NewStore(f.homes, log)
	endpoint, err := conversations.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conversations.CloseEndpoint(ctx, endpoint) })
	if err = conversations.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	conversations.SetCurrentEndpoint(endpoint)
	created, err := conversations.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}})
	if err != nil || created.Attachment == nil {
		t.Fatalf("conversation: %v attachment=%v", err, created.Attachment)
	}
	resolver := func(ctx context.Context, conv seam.OpaqueID) (seam.ConfigRevision, seam.AcceptedWorkspace, error) {
		rev := authority.Current().Revision
		selected, err := resolve(ctx, conv, rev)
		selected.ConversationID = conv
		return seam.ConfigRevisionInt(int64(rev)), selected, err
	}
	s, err := NewStore(StoreConfig{Homes: f.homes, Conversations: conversations, Configuration: authority, Logger: log, ResolveWorkspace: resolver, Pools: onePool{pool: routing.Pool{ID: "pool"}}})
	if err != nil {
		t.Fatal(err)
	}
	s.SetWorktreeCleanupReview(cleanupReviewGate(true))
	s.SetCommandJobActivityReader(cleanupActivityReader{})
	supported := true
	capabilities := &seam.ModelCapabilities{ToolCalling: &supported}
	parentRoute := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: seam.OpaqueID(descriptor.ID), RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 7, ConfigurationRevision: authority.Current().Revision, BillingLaneID: "payer", VendorModelID: "claude-opus-5-5", ExecutionMode: seam.ExecutionModeOrdinary}, ObservationAt: time.Now().UTC(), Capabilities: capabilities}
	pool := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{PoolID: "pool"}, ObservationProvenance: seam.RouteModelObservationUnavailable, Capabilities: capabilities}
	cmd := seam.DAGCreateCommand{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: created.Attachment.AttachmentID, AttachmentRevision: created.Attachment.Revision, ConversationID: created.Conversation.ConversationID}, CommandID: seam.NewOpaqueID(), ExpectedHeadID: created.Conversation.HeadID, ExpectedGeneration: created.Conversation.Generation, ExpectedConfigRevision: authority.Current().Revision, ParentRouteModel: parentRoute,
		Definition: seam.DAGDefinition{Title: "test", Tasks: []seam.DAGTaskSpec{{Key: "first", Title: "First", StandingAgentID: seam.StandingAgentID, Instructions: "first", RouteModel: pool}}}}
	return s, cmd, logs
}

func savedRunCount(t *testing.T, s *Store) int {
	t.Helper()
	jobs, err := s.jobs()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := jobs.ListRetainedStrict(kindDAG)
	if err != nil {
		t.Fatal(err)
	}
	return len(rows)
}

// Race in real CreateDAG: the workspace is read first and claimed later. A sweep
// that removes the checkout in between must not let CreateDAG save a run whose
// workspace is gone: the create is refused with a typed cause, and no run is saved.
func TestCreateDAGRefusesWorkspaceRemovedBetweenReadAndClaim(t *testing.T) {
	f := newCleanupFixture(t, "parent-run", "failed", "active")
	var s *Store
	var sweepErr error
	s, cmd, logs := realCreateStore(t, f, func(ctx context.Context, _ seam.OpaqueID, _ uint64) (seam.AcceptedWorkspace, error) {
		// The resolver has just read the checkout path; the whole sweep runs
		// before CreateDAG goes on to claim it.
		sweepErr = s.SweepTerminalWorktrees(ctx)
		return seam.AcceptedWorkspace{Path: f.worktree.Path, Source: "conversation"}, nil
	})
	before := savedRunCount(t, s)
	_, err := s.CreateDAG(context.Background(), cmd)
	if sweepErr != nil {
		t.Fatal(sweepErr)
	}
	if f.hasPath() {
		t.Fatalf("fixture did not exercise the race: the sweep kept the checkout: %s", logs.String())
	}
	var typedErr seam.TypedError
	if err == nil || !errors.As(err, &typedErr) || typedErr.UnderlyingCause.Type != "workspace_checkout_removed" {
		t.Fatalf("create with a swept workspace: err=%v, want typed workspace_checkout_removed; logs=%s", err, logs.String())
	}
	if got := savedRunCount(t, s); got != before {
		t.Fatalf("a run was saved against a removed workspace: runs %d -> %d", before, got)
	}
	if !strings.Contains(logs.String(), "cause=worker_checkout_removed") {
		t.Fatalf("refusal was not logged with its cause: %s", logs.String())
	}
}

// Sibling liveness: with a still-running run's checkout as the workspace, the
// sweep leaves it and a new run starts normally in it.
func TestCreateDAGStartsNormallyInLiveCheckout(t *testing.T) {
	f := newCleanupFixture(t, "live-run", "running", "active")
	live, err := f.store.copyRun("live-run")
	if err != nil {
		t.Fatal(err)
	}
	live.State = "running"
	writeRun(t, f, live)
	s, cmd, logs := realCreateStore(t, f, func(context.Context, seam.OpaqueID, uint64) (seam.AcceptedWorkspace, error) {
		return seam.AcceptedWorkspace{Path: f.worktree.Path, Source: "conversation"}, nil
	})
	if err = s.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(f.worktree.Path); err != nil {
		t.Fatalf("sweep touched a running run's checkout: %v", err)
	}
	out, err := s.CreateDAG(context.Background(), cmd)
	if err != nil || out.RunID == "" {
		t.Fatalf("new run did not start in the live checkout: %+v err=%v logs=%s", out, err, logs.String())
	}
	// The claim was released: a sweep of a (now terminal) checkout is not blocked by it.
	if len(s.checkouts.claims) != 0 {
		t.Fatalf("claim still held after create: %v", s.checkouts.claims)
	}
	if _, _, ierr := gitworktree.Inspect(context.Background(), slog.Default(), f.worktree.Path); ierr != nil {
		t.Fatalf("workspace not inspectable: %v", ierr)
	}
}
