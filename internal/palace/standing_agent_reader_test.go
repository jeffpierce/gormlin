package palace

import (
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestStandingAgentReaderKeepsOtherAgentsWhenOneBodyFails(t *testing.T) {
	view := &authorityFakeView{
		database:   "agents",
		generation: Generation{Database: "agents", Digest: "generation-digest", Sequence: 9},
		memories: []Memory{
			{ID: 1, MemoryType: "agent_def", Subject: "agent:prime:main", Content: "name: Prime\nenabled: true\nstanding: true\n"},
			{ID: 2, MemoryType: "agent_def", Subject: "worker:broken", Content: "unknownField: ignored-by-old-quarry\n"},
			{ID: 3, MemoryType: "agent_def", Subject: "worker:ready", Content: "name: Ready\nenabled: true\nstanding: true\n"},
			{ID: 4, MemoryType: "note", Subject: "not-an-agent", Content: "name: Note\n"},
			{ID: 5, MemoryType: "agent_def", Subject: "worker:nameless", Content: "enabled: true\nstanding: true\n"},
		},
	}
	rows, err := readStandingAgentView(t.Context(), view)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 || rows[0].Body == nil || rows[1].Refusal == nil || rows[2].Body == nil || rows[3].Refusal == nil {
		t.Fatalf("one bad body masked a peer or became a partial definition: %+v", rows)
	}
	if rows[1].Refusal.Code != seam.CodeProtocolUnqualified || rows[1].Body != nil {
		t.Fatalf("malformed body was not a per-agent protocol refusal: %+v", rows[1])
	}
	if !rows[0].Standing || !rows[0].Enabled || !rows[2].Standing || !rows[2].Enabled || rows[2].Provenance.Digest != "generation-digest" || rows[2].Provenance.Sequence != 9 {
		t.Fatalf("standing flags or generation provenance lost: %+v", rows)
	}
}

func TestStandingAgentReaderUsesCataloguedPalaceView(t *testing.T) {
	store, err := Open(t.Context(), t.TempDir(), "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureAgentsDatabase(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.MutateMemory(t.Context(), seam.PalaceMemoryMutation{
		CommandID: "agent-reader-save", Database: "agents", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "agent_def", Subject: "agent:prime:main", Content: "name: Prime\nenabled: true\nstanding: true\n"},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := store.ReadStandingAgents(t.Context(), seam.StandingAgentScope{Database: "agents", Profile: "prime"})
	if err != nil || len(rows) != 1 || rows[0].Body == nil || !rows[0].Standing || rows[0].Provenance.Digest == "" {
		t.Fatalf("catalogued reader failed to publish the saved body: rows=%+v err=%v", rows, err)
	}
}

func TestStandingAgentReaderRefusesDuplicateSubjectWithoutNewestWins(t *testing.T) {
	view := &authorityFakeView{database: "agents", generation: Generation{Database: "agents", Digest: "d", Sequence: 1},
		memories: []Memory{
			{ID: 10, MemoryType: "agent_def", Subject: "worker:same", Content: "name: Genuine\nenabled: true\nstanding: true\n"},
			{ID: 11, MemoryType: "agent_def", Subject: "worker:same", Content: "name: Shadow\nenabled: true\nstanding: true\n"},
			{ID: 12, MemoryType: "agent_def", Subject: "worker:other", Content: "name: Other\nenabled: true\n"},
		}}
	rows, err := readStandingAgentView(t.Context(), view)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Standing || rows[0].Enabled || rows[0].Body != nil || rows[0].Refusal == nil || rows[0].Refusal.UnderlyingCause.Type != "agent_subject_ambiguous" || rows[1].Body == nil {
		t.Fatalf("duplicate did not refuse only the claimed subject: %+v", rows)
	}
}
