package config

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

type electionCaptureStub struct {
	called seam.StandingAgentCapture
	value  seam.StandingAgentCapturedDefinition
}

func (s *electionCaptureStub) CaptureStandingAgent(_ context.Context, in seam.StandingAgentCapture) (seam.StandingAgentCapturedDefinition, error) {
	s.called = in
	return s.value, nil
}

func TestHydrateDAGAgentsKeepsEmptyWireArray(t *testing.T) {
	agents, err := (&Authority{}).HydrateDAGAgents(context.Background(), 1, []seam.DAGAgentSummary{})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(agents)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != "[]" {
		t.Fatalf("empty DAG agents encoded as %s, want []", encoded)
	}
}

func TestHydrateDAGAgentsPreservesUnavailableDefinitionAsRefusal(t *testing.T) {
	agents, err := (&Authority{}).HydrateDAGAgents(context.Background(), 1, []seam.DAGAgentSummary{{
		StandingAgentID: "agent:worker", DefinitionRevision: 2,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(agents) != 1 || agents[0].DefinitionRefusal == nil || agents[0].DefinitionRefusal.Revision != 2 {
		t.Fatalf("unavailable definition lost its refusal: %+v", agents)
	}
	if agents[0].DisplayName != "" || agents[0].Enabled != nil {
		t.Fatal("unavailable definition must not claim resolved display fields")
	}
}

func TestStandingElectionCapturesOutsideLedgerData(t *testing.T) {
	name, enabled, standing, instructions := "Sandy", true, true, "private persona instructions"
	store := &electionCaptureStub{value: seam.StandingAgentCapturedDefinition{
		Reference:  seam.PalaceInstructionRef{Database: "agents", MemoryID: 42, Digest: strings.Repeat("a", 64)},
		BodyDigest: strings.Repeat("b", 64),
		Body:       seam.StandingAgentBody{Name: &name, Enabled: &enabled, Standing: &standing, Instructions: &instructions},
	}}
	a := NewAuthority(Defaults(), nil)
	a.SetStandingAgentCaptureStore(store)
	p := &PreparedControlChange{command: seam.ConfigApplyCommand{Patch: seam.ConfigPatch{StandingAgent: &seam.StandingAgentEdit{
		StandingAgentID: "agent:test", Election: &seam.StandingAgentElection{Database: "agents", MemoryID: 42, ExpectedUpdatedAt: "2026-09-24T00:00:00Z"},
	}}}, next: &Snapshot{Revision: 2}}
	a.prepareStandingElection(context.Background(), p)
	if p.electedSource == nil || p.electedSource.ConfigRevision != 2 || p.electedSource.Revision != 1 || !standingagent.ValidDigest(p.electedSource.DefinitionDigest) {
		t.Fatalf("election source not prepared: %+v", p.electedSource)
	}
	if store.called.ExpectedUpdatedAt != "2026-09-24T00:00:00Z" || store.called.StandingAgentID != "agent:test" {
		t.Fatalf("capture lost exact command coordinates: %+v", store.called)
	}
	raw, err := json.Marshal(p.electedSource)
	if err != nil || strings.Contains(string(raw), instructions) {
		t.Fatalf("election source leaked body: %s, %v", raw, err)
	}
}

func TestStandingElectionRevisionAndShape(t *testing.T) {
	edit := seam.StandingAgentEdit{StandingAgentID: "agent:test", ExpectedDefinitionRevision: 2,
		Election: &seam.StandingAgentElection{Database: "agents", MemoryID: 42, ExpectedUpdatedAt: "2026-09-24T00:00:00Z"}}
	if code, err := validateElectionEdit(edit, map[string]uint64{"agent:test": 1}); err == nil || code != seam.CodeGenerationStale {
		t.Fatalf("stale election accepted: %s %v", code, err)
	}
	edit.ExpectedDefinitionRevision = 1
	if code, err := validateElectionEdit(edit, map[string]uint64{"agent:test": 1}); err != nil {
		t.Fatalf("valid election rejected: %s %v", code, err)
	}
	edit.Instructions = "must not enter the ledger"
	if code, err := validateElectionEdit(edit, map[string]uint64{"agent:test": 1}); err == nil || code != seam.CodeConfigInvalid {
		t.Fatalf("inline body accepted: %s %v", code, err)
	}
}
