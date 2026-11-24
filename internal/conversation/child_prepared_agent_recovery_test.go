package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type preparedRecoveryEntries struct{ err error }

func (e preparedRecoveryEntries) ReadStandingAgent(context.Context, seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	return nil, e.err
}
func (e preparedRecoveryEntries) ListStandingAgents(context.Context) ([]seam.StandingAgentDefinition, []seam.StandingAgentRefusal, error) {
	return nil, nil, e.err
}

func recoveryDuplicateError() seam.TypedError {
	d := &seam.StandingAgentDuplicateEvidence{Total: 12, Count: 8}
	for i := range d.EntryIDs {
		d.EntryIDs[i] = int64(i + 1)
	}
	return seam.TypedError{Code: seam.CodeAgentUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetryAfterUserAction, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationOperatorAttention, Message: "original full diagnostic including #12",
		UnderlyingCause: seam.UnderlyingCause{Source: "palace.agents", Type: "agent_def_duplicate"}, StandingAgentDuplicate: d}
}

func TestPreparedAgentRecoveryKeepsBoundedKnownEvidence(t *testing.T) {
	original := recoveryDuplicateError()
	r := summarizePreparedAgentFailure(original)
	if !r.Failed || !r.Known || r.Disposition != "hold" || !r.Truncated || !r.DetailsOmitted || r.Duplicate == nil || r.Duplicate.Total != 12 || r.Duplicate.EntryIDs[7] != 8 {
		t.Fatalf("summary = %+v", r)
	}
	b, err := json.Marshal(r)
	if err != nil || len(b) > 4096 || strings.Contains(string(b), original.Message) {
		t.Fatalf("summary budget or redaction failed: %d bytes: %s (%v)", len(b), b, err)
	}
	// Unknown graphs cannot be reduced by opportunistically finding a typed
	// error within them: the wrapper may contain other unbounded state.
	unknown := summarizePreparedAgentFailure(errors.Join(original, errors.New(strings.Repeat("x", 10000))))
	if !unknown.Failed || unknown.Known || unknown.Disposition != "hold" {
		t.Fatalf("unknown graph was classified: %+v", unknown)
	}
	missing := original
	missing.StandingAgentDuplicate = nil
	if r := summarizePreparedAgentFailure(missing); !r.Failed || r.Known {
		t.Fatalf("unproved duplicate was classified: %+v", r)
	}
}

func TestPreparedAdmissionRetainsOriginalErrorAndDetachedSummary(t *testing.T) {
	ctx := context.Background()
	s, parent, _ := rehomeFixture(t)
	oldAuthority := hub.standingAuthority()
	hub.setAuthority(config.NewAuthority(config.Defaults(), nil))
	t.Cleanup(func() { hub.setAuthority(oldAuthority) })
	s.SetWorkBindingValidator(func(context.Context, uint64, seam.WorkBindingIntent) error { return nil })
	original := recoveryDuplicateError()
	authority := config.NewAuthority(config.Defaults(), nil)
	authority.SetStandingAgentEntries(preparedRecoveryEntries{err: original})
	s.SetStandingAgentAuthority(authority)
	binding := seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "payer"}
	cmd := seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ExpectedConfigRevision: 1, Source: parent, Destination: parent,
		ChildStandingAgentID: seam.StandingAgentID, Binding: binding, Title: "Fixture child", Input: seam.TextContent("fixture")}
	prepared, err := s.PrepareChildAdmission(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	// Preparation and subsequent standing validation are distinct reads.
	// Resolve the latter so this witness reaches the original prepared error
	// even if the live definition was repaired in the meantime.
	hub.setAuthority(config.NewAuthority(config.Defaults(), nil))
	if !reflect.DeepEqual(prepared.inner.agentErr, original) {
		t.Fatalf("live error changed: %v", prepared.inner.agentErr)
	}
	first := prepared.AgentRecovery()
	if !first.Known || first.Duplicate == nil || first.Duplicate.EntryIDs[0] != 1 {
		t.Fatalf("missing prepared evidence: %+v", first)
	}
	first.Duplicate.EntryIDs[0] = 99
	if next := prepared.AgentRecovery(); next.Duplicate == nil || next.Duplicate.EntryIDs[0] != 1 {
		t.Fatalf("caller changed retained summary: %+v", next)
	}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "fixture", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	beforeAgent := errors.New("synthetic producer validation refusal")
	refusing, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return beforeAgent })
	if err != nil {
		t.Fatal(err)
	}
	selection := &PreparedAgentFailureSelection{}
	owner := ChildAdmissionOwner{Retain: func(seam.ChildAdmission) error { t.Fatal("child was retained"); return nil }, Activate: func(func() error) error { t.Fatal("child was activated"); return nil }, AgentFailureSelection: selection}
	_, err = s.AdmitOwnedSelectionPreparedChild(ctx, refusing, prepared, &binding, nil, owner)
	var earlier seam.TypedError
	if !errors.As(err, &earlier) || earlier.UnderlyingCause.Type != "producer_resource_refused" {
		t.Fatalf("earlier producer validation lost precedence: %v", err)
	}
	if _, selected := selection.Snapshot(); selected {
		t.Fatal("earlier refusal incorrectly selected the prepared-agent error")
	}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.AdmitOwnedSelectionPreparedChild(ctx, producer, prepared, &binding, nil, owner)
	if !reflect.DeepEqual(err, original) {
		t.Fatalf("live caller did not receive original prepared error: %v", err)
	}
	selectedSummary, selected := selection.Snapshot()
	if !selected || !selectedSummary.Known || selectedSummary.Duplicate == nil || selectedSummary.Duplicate.Total != 12 {
		t.Fatalf("actual prepared branch did not select bounded evidence: %+v %v", selectedSummary, selected)
	}
	unknownErr := errors.New("opaque original preparation error")
	authority.SetStandingAgentEntries(preparedRecoveryEntries{err: unknownErr})
	unknownPrepared, err := s.PrepareChildAdmission(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	unknown := unknownPrepared.AgentRecovery()
	if !unknown.Failed || unknown.Known || unknown.Disposition != "hold" {
		t.Fatalf("unknown prepared failure was not held: %+v", unknown)
	}
	unknownSelection := &PreparedAgentFailureSelection{}
	owner.AgentFailureSelection = unknownSelection
	_, err = s.AdmitOwnedSelectionPreparedChild(ctx, producer, unknownPrepared, &binding, nil, owner)
	if err != unknownErr {
		t.Fatalf("live caller lost opaque original failure: %v", err)
	}
	if got, selected := unknownSelection.Snapshot(); !selected || got.Known || got.Disposition != "hold" {
		t.Fatalf("opaque selected failure was not held: %+v %v", got, selected)
	}
}
