package dag

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// retryFixture is a run with real admission: config authority, conversation
// store and Jobs store over one data root. Task "task" is a root; task "after"
// depends on it. Callers of the dag tool are mapped by operation id: op-parent
// is the run's parent agent, op-other an unrelated agent.
type retryFixture struct {
	t        *testing.T
	ctx      context.Context
	root     string
	h        *homes.Homes
	auth     *config.Authority
	endpoint seam.SurfaceEndpoint
	parent   seam.ConversationCoordinate
	s        *Store
	run      seam.OpaqueID
	logs     *bytes.Buffer
}

func newRetryFixture(t *testing.T) *retryFixture {
	t.Helper()
	f := &retryFixture{t: t, ctx: context.Background(), root: t.TempDir(), logs: &bytes.Buffer{}}
	var err error
	if f.h, err = openDAGTestHomesAtRoot(t, f.root, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.h.Jobs.FlushActiveSet(2 * time.Second); err != nil {
			t.Errorf("flush retry fixture active set before temp cleanup: %v", err)
		}
	})
	desc, _ := providerconfig.DefaultRegistry().Lookup(providerconfig.RouteTypeAnthropicAPIMessages)
	seed := config.Defaults().WithDataRoot(f.root)
	seed.Providers = &config.ProviderState{RouteGenerations: map[string]int{"route": 4}, Desired: providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion,
		Vendors:      []providerconfig.Vendor{{ID: desc.VendorID, Label: "fixture", Enabled: true}},
		Accounts:     []providerconfig.Account{{ID: "account", VendorID: desc.VendorID, Label: "fixture", Enabled: true}},
		BillingLanes: []providerconfig.BillingLane{{ID: "payer", IntendedClass: desc.IntendedBillingClass}},
		Bindings: []providerconfig.Binding{{ID: "explicit-binding", RouteID: "route", VendorModelID: "claude-haiku-4-5",
			Mode: seam.ExecutionModeOrdinary, BillingLaneID: "payer", Label: "Explicit binding", Enabled: true}},
		Credentials: []providerconfig.CredentialReference{{ID: "credential", AccountID: "account", SourceID: "source", Enabled: true, Uses: []providerconfig.CredentialUse{{RouteID: "route", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, ExpectedCredentialClass: desc.CredentialClass}}}},
		Routes:      []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: desc.ID, CredentialID: "credential", BillingLaneID: "payer", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, Enabled: true}}}}
	if f.auth, err = config.OpenAuthorityWithOptions(f.ctx, f.h, seed, config.InitialSeedOptions{}, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.auth.Close() })
	f.auth.SetStandingAgentEntries(noStandingAgents{})
	f.open()
	parent, err := f.s.conversations.NewConversation(f.ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: f.endpoint}})
	if err != nil {
		t.Fatal(err)
	}
	f.parent = parent.Conversation
	choice := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: seam.OpaqueID(desc.ID), RouteGeneration: 4,
		CredentialReference: "credential", CredentialGeneration: 7, ConfigurationRevision: f.auth.Current().Revision, BillingLaneID: "payer",
		VendorModelID: "claude-opus-5-5", ExecutionMode: seam.ExecutionModeOrdinary}, ObservationAt: time.Now().UTC()}
	spec := func(key string, deps ...string) seam.DAGTaskSpec {
		return seam.DAGTaskSpec{Key: key, Title: key + " title", StandingAgentID: seam.StandingAgentID, Instructions: "do " + key, DependsOn: deps}
	}
	f.run = seam.NewOpaqueID()
	run := &runDoc{RunID: f.run, Principal: string(f.endpoint.PrincipalID), Parent: f.parent, ParentBinding: dagSelection{RouteModel: choice}, State: "pending", CreatedAt: now(),
		Tasks: []*taskDoc{{ID: "task", Key: "task", State: "ready", Spec: spec("task"), Binding: dagSelection{RouteModel: choice}},
			{ID: "after", Key: "after", State: "pending", Spec: spec("after", "task"), Binding: dagSelection{RouteModel: choice}}},
		Edges: []edgeDoc{{Parent: "task", Child: "after"}}}
	if err = f.s.insert(run); err != nil {
		t.Fatal(err)
	}
	return f
}

// open builds the conversation and Jobs owners over the data root, as a
// Gormlin start does.
func (f *retryFixture) open() {
	f.t.Helper()
	c := conversation.NewStore(f.h, slog.New(slog.DiscardHandler))
	if err := c.EnableTranscriptFiles(filepath.Join(f.root, "transcripts")); err != nil {
		f.t.Fatal(err)
	}
	c.SetStandingAgentAuthority(f.auth)
	if f.endpoint.EndpointID == "" {
		endpoint, err := c.OpenEndpoint(f.ctx, seam.NewOpaqueID())
		if err != nil {
			f.t.Fatal(err)
		}
		f.endpoint = endpoint
		f.t.Cleanup(func() { _ = c.CloseEndpoint(f.ctx, endpoint) })
	}
	c.SetCurrentEndpoint(f.endpoint)
	s, err := NewStore(StoreConfig{Homes: f.h, Conversations: c, Configuration: f.auth, Logger: slog.New(slog.NewTextHandler(f.logs, nil))})
	if err != nil {
		f.t.Fatal(err)
	}
	s.acceptedCaller = func(_ context.Context, actor seam.LiveControlActor) (seam.Accepted, error) {
		switch actor.OperationID {
		case "op-parent":
			return seam.Accepted{ConversationID: f.parent.ConversationID, StandingAgentID: f.parent.StandingAgentID}, nil
		case "op-other":
			return seam.Accepted{ConversationID: "elsewhere", StandingAgentID: "other-agent"}, nil
		}
		return seam.Accepted{}, errors.New("no accepted caller")
	}
	f.s = s
}

func (f *retryFixture) producer() *conversation.WorkProducer {
	f.t.Helper()
	p, _, err := f.s.OpenWorkProducer(f.ctx, f.ctx, f.run)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// admit starts the task's first attempt and returns its id and work origin.
func (f *retryFixture) admit(task seam.OpaqueID) (seam.OpaqueID, seam.OpaqueID) {
	f.t.Helper()
	a, err := f.s.admitTask(f.ctx, f.producer(), f.run, task, false)
	if err != nil {
		f.t.Fatalf("admission of %s: %v", task, err)
	}
	return a.AttemptID, a.WorkOriginID
}

// restartInterrupted closes Gormlin under a running attempt: boot marks the
// child job interrupted, the new process captures its restart outcome, and
// the run is reconciled, as a start does.
func (f *retryFixture) restartInterrupted(attempt seam.OpaqueID) {
	f.t.Helper()
	if _, err := f.h.Jobs.MarkInterrupted(); err != nil {
		f.t.Fatal(err)
	}
	f.open()
	var adm seam.ChildAdmission
	if err := f.s.read(f.run, func(r *runDoc) error { _, a := r.attempt(attempt); adm = *a.Admission; return nil }); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.s.conversations.CaptureChildResult(f.ctx, f.producer(), seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: adm.ProducerRevision,
		ChildWorkOriginID: adm.WorkOriginID, Source: conversation.RestartSource(adm)}); err != nil {
		f.t.Fatalf("restart capture: %v", err)
	}
	if err := f.s.Reconcile(f.ctx, f.run); err != nil {
		f.t.Fatalf("reconcile: %v", err)
	}
}

// retry sends the retry the person (operation "") or a dag tool caller sends.
func (f *retryFixture) retry(task, attempt, operation seam.OpaqueID) (seam.DAGMutation, error) {
	cmd := seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(), Action: "retry", RunID: f.run, TaskID: task, ExpectedAttemptID: attempt}
	if operation != "" {
		cmd.FromAgent, cmd.Actor = true, &seam.LiveControlActor{OperationID: operation, ToolCallID: "call", StandingAgentID: f.parent.StandingAgentID}
	}
	return f.s.retryAttempt(f.ctx, cmd)
}

// state reads the run: its state, its Stop, and each task's state and attempts.
func (f *retryFixture) state() (*runDoc, error) {
	var out *runDoc
	err := f.s.read(f.run, func(r *runDoc) error { var err error; out, err = cloneRun(r); return err })
	return out, err
}

func refusalCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.UnderlyingCause.Type
	}
	return ""
}
