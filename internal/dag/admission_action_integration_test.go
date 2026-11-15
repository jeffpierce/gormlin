package dag

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type admissionActionEntries struct {
	reads  atomic.Int32
	err    error
	repeat bool
}

func (e *admissionActionEntries) ReadStandingAgent(context.Context, seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	// Preparation sees the original failure; the later, independently ordered
	// standing-agent validation succeeds, allowing that prepared failure to be
	// selected at the real admission boundary.
	if e.reads.Add(1) != 1 && !e.repeat {
		return nil, nil
	}
	return nil, e.err
}
func (e *admissionActionEntries) ListStandingAgents(context.Context) ([]seam.StandingAgentDefinition, []seam.StandingAgentRefusal, error) {
	return nil, nil, nil
}

// The real DAG admission must carry the selected original error into recovery
// and retain its original Jobs use through drain. The synthetic fixture does
// not create a worktree or make provider/network calls.
func TestPreparedAdmissionSelectedFailureReachesRecoveryAndDrain(t *testing.T) {
	typed := seam.TypedError{Code: seam.CodeAgentUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationOperatorAttention, Message: "original synthetic duplicate refusal",
		UnderlyingCause:        seam.UnderlyingCause{Source: "palace.agents", Type: "agent_def_duplicate"},
		StandingAgentDuplicate: &seam.StandingAgentDuplicateEvidence{Total: 2, Count: 2, EntryIDs: [8]int64{1, 2}}}
	for _, test := range []struct {
		name         string
		original     error
		recoveryText string
		earlier      bool
	}{
		{"typed", typed, "2 duplicate entries", false},
		{"opaque", errors.New("opaque original failure"), "unclassified", false},
		{"earlier_validation", typed, "exact identity cannot yet be verified", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			exercisePreparedAdmissionRecovery(t, test.original, test.recoveryText, test.earlier)
		})
	}
}

func exercisePreparedAdmissionRecovery(t *testing.T, original error, recoveryText string, earlier bool) {
	t.Helper()
	ctx, root := context.Background(), t.TempDir()
	log := slog.New(slog.DiscardHandler)
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	desc, ok := providerconfig.DefaultRegistry().Lookup(providerconfig.RouteTypeAnthropicAPIMessages)
	if !ok {
		t.Fatal("route descriptor unavailable")
	}
	seed := config.Defaults().WithDataRoot(root)
	seed.Providers = &config.ProviderState{RouteGenerations: map[string]int{"route": 4}, Desired: providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion,
		Vendors:      []providerconfig.Vendor{{ID: desc.VendorID, Label: "fixture", Enabled: true}},
		Accounts:     []providerconfig.Account{{ID: "account", VendorID: desc.VendorID, Label: "fixture", Enabled: true}},
		BillingLanes: []providerconfig.BillingLane{{ID: "payer", IntendedClass: desc.IntendedBillingClass}},
		Credentials:  []providerconfig.CredentialReference{{ID: "credential", AccountID: "account", SourceID: "source", Enabled: true, Uses: []providerconfig.CredentialUse{{RouteID: "route", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, ExpectedCredentialClass: desc.CredentialClass}}}},
		Routes:       []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: desc.ID, CredentialID: "credential", BillingLaneID: "payer", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, Enabled: true}}}}
	authority, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	c := conversation.NewStore(h, log)
	if err = c.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	endpoint := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()}
	c.SetCurrentEndpoint(endpoint)
	created, err := c.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}})
	if err != nil {
		t.Fatal(err)
	}
	entries := &admissionActionEntries{err: original, repeat: earlier}
	authority.SetStandingAgentEntries(entries)
	c.SetStandingAgentAuthority(authority)
	s, err := NewStore(StoreConfig{Homes: h, Conversations: c, Configuration: authority, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	choice := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: seam.OpaqueID(desc.ID), RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 7, ConfigurationRevision: authority.Current().Revision, BillingLaneID: "payer", VendorModelID: "claude-opus-5-5", ExecutionMode: seam.ExecutionModeOrdinary}, ObservationAt: time.Now().UTC()}
	run := &runDoc{RunID: seam.NewOpaqueID(), Principal: string(endpoint.PrincipalID), Parent: created.Conversation, ParentBinding: dagSelection{RouteModel: choice}, State: "pending", CreatedAt: now(),
		Tasks: []*taskDoc{{ID: "task", State: "ready", Spec: seam.DAGTaskSpec{Title: "fixture", StandingAgentID: seam.StandingAgentID, Instructions: "fixture"}, Binding: dagSelection{RouteModel: choice}}}}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	producer, _, err := s.OpenWorkProducer(ctx, ctx, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.admitTask(ctx, producer, run.RunID, "task", false)
	var typedErr seam.TypedError
	if !reflect.DeepEqual(err, original) {
		t.Fatalf("live result = %v", err)
	}
	reads := entries.reads.Load()
	if reads != 2 {
		t.Fatalf("preparation and live validation reads = %d", reads)
	}
	err = s.RecoverAdmissions(ctx, run.RunID)
	wantType := "child_prepared_agent_held"
	if earlier {
		wantType = "child_admission_unknown"
	}
	if !errors.As(err, &typedErr) || typedErr.UnderlyingCause.Type != wantType {
		rootID, rootErr := h.Jobs.TryAuthorityID(ctx)
		preparedAdmissions.Lock()
		action := preparedAdmissions.items[preparedAdmissionKey{root: rootID, run: string(run.RunID), task: "task"}]
		preparedAdmissions.Unlock()
		var pending *seam.ChildCreateCommand
		_ = s.read(run.RunID, func(r *runDoc) error { pending = r.Tasks[0].Attempts[0].AdmissionPending; return nil })
		t.Fatalf("recovery result = %v; root=%q rootErr=%v action=%+v pending=%+v", err, rootID, rootErr, action, pending)
	}
	if !strings.Contains(typedErr.Message, recoveryText) {
		t.Fatalf("recovery omitted its bounded classification: %v", err)
	}
	if entries.reads.Load() != reads {
		t.Fatal("recovery retried agent preparation")
	}
	drain := s.BeginAdmissionDrain()
	select {
	case <-drain:
		t.Fatal("unresolved action drained")
	default:
	}
	if err = h.Jobs.Close(); !errors.Is(err, jobfiles.ErrStoreBusy) {
		t.Fatalf("original Jobs use not held: %v", err)
	}
	// Test cleanup only: production retains the unresolved action until a
	// future owner can prove settlement; this is not a recovery operation.
	rootID, err := h.Jobs.TryAuthorityID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	key := preparedAdmissionKey{root: rootID, run: string(run.RunID), task: "task"}
	preparedAdmissions.Lock()
	action := preparedAdmissions.items[key]
	delete(preparedAdmissions.items, key)
	preparedAdmissions.Unlock()
	if action == nil {
		t.Fatal("original action missing")
	}
	action.use.finish()
	select {
	case <-drain:
	case <-time.After(5 * time.Second):
		t.Fatal("test use did not drain")
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
}
