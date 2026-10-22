package palace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

func TestStandingAgentCapturePinsValidatedPalaceBytes(t *testing.T) {
	store, err := Open(t.Context(), t.TempDir(), "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureAgentsDatabase(t.Context()); err != nil {
		t.Fatal(err)
	}
	first, err := store.MutateMemory(t.Context(), seam.PalaceMemoryMutation{
		CommandID: "agent-save", Database: "agents", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "agent_def", Subject: "agent:prime:main",
			Content: "name: Prime\nenabled: true\nstanding: true\ndatabase: personal\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	in := seam.StandingAgentCapture{StandingAgentID: "agent:prime:main", Database: "agents",
		MemoryID: first.Memory.ID, ExpectedUpdatedAt: first.Memory.UpdatedAt}
	captured, err := store.CaptureStandingAgent(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(first.Memory.Content))
	if captured.BodyDigest != hex.EncodeToString(sum[:]) || captured.Reference.Database != "agents" ||
		captured.Reference.MemoryID != first.Memory.ID || captured.Body.Name == nil || *captured.Body.Name != "Prime" ||
		captured.Body.Database == nil || *captured.Body.Database != "personal" {
		t.Fatalf("capture lost exact source bytes or typed body: %+v", captured)
	}
	if captured.Reference.Digest == captured.BodyDigest {
		t.Fatal("Palace snapshot identity was conflated with the raw body digest")
	}
	update := seam.PalaceMemoryMutation{CommandID: "agent-edit", Database: "agents", Action: "save",
		ExpectedUpdatedAt: first.Memory.UpdatedAt, Memory: first.Memory}
	update.Memory.Content = "name: New Prime\nenabled: true\nstanding: true\n"
	if _, err := store.MutateMemory(t.Context(), update); err != nil {
		t.Fatal(err)
	}
	resolved, err := store.ResolveInstruction(t.Context(), captured.Reference)
	if err != nil || resolved.Content != first.Memory.Content {
		t.Fatalf("captured definition changed after source edit: %+v %v", resolved.Reference, err)
	}
	definitionDigest, err := standingagent.PalaceDefinitionDigest(in.StandingAgentID, 1, captured.Body)
	if err != nil {
		t.Fatal(err)
	}
	elected := seam.StandingAgentElectedSource{StandingAgentID: in.StandingAgentID, Revision: 1, ConfigRevision: 1,
		Reference: captured.Reference, BodyDigest: captured.BodyDigest, DefinitionDigest: definitionDigest}
	pinned, err := store.ResolveStandingAgentCapture(t.Context(), elected)
	if err != nil || pinned.Name == nil || *pinned.Name != "Prime" || pinned.Database == nil || *pinned.Database != "personal" {
		t.Fatalf("elected definition followed mutable source: %+v %v", pinned, err)
	}
	corrupt := elected
	corrupt.DefinitionDigest = "0000000000000000000000000000000000000000000000000000000000000000"
	_, err = store.ResolveStandingAgentCapture(t.Context(), corrupt)
	var typed *seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeAgentUnavailable {
		t.Fatalf("mismatched election digest accepted: %v", err)
	}
	corrupt = elected
	corrupt.StandingAgentID = "worker:other"
	_, err = store.ResolveStandingAgentCapture(t.Context(), corrupt)
	if !errors.As(err, &typed) || typed.Code != seam.CodeAgentUnavailable {
		t.Fatalf("mismatched agent identity accepted: %v", err)
	}
	corrupt = elected
	corrupt.Reference.Digest = "0000000000000000000000000000000000000000000000000000000000000000"
	_, err = store.ResolveStandingAgentCapture(t.Context(), corrupt)
	if !errors.As(err, &typed) || typed.Code != seam.CodeAgentUnavailable {
		t.Fatalf("missing elected snapshot accepted: %v", err)
	}
	_, err = store.CaptureStandingAgent(t.Context(), in)
	if !errors.As(err, &typed) || typed.Code != seam.CodeGenerationStale {
		t.Fatalf("stale source accepted: %v", err)
	}
}

func TestStandingAgentCaptureRefusesShadowAndWrongType(t *testing.T) {
	store, err := Open(t.Context(), t.TempDir(), "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureAgentsDatabase(t.Context()); err != nil {
		t.Fatal(err)
	}
	first, err := store.MutateMemory(t.Context(), seam.PalaceMemoryMutation{
		CommandID: "agent-one", Database: "agents", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "agent_def", Subject: "worker:a", Content: "name: Worker\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	shadow, err := store.MutateMemory(t.Context(), seam.PalaceMemoryMutation{
		CommandID: "agent-shadow", Database: "agents", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "agent_def", Subject: "worker:a", Content: "name: Shadow\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CaptureStandingAgent(t.Context(), seam.StandingAgentCapture{
		StandingAgentID: "worker:a", Database: "agents", MemoryID: first.Memory.ID,
		ExpectedUpdatedAt: first.Memory.UpdatedAt,
	})
	var typed *seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeAgentUnavailable {
		t.Fatalf("shadowing definition was elected: %v", err)
	}
	if _, err := store.MutateMemory(t.Context(), seam.PalaceMemoryMutation{
		CommandID: "agent-shadow-delete", Database: "agents", Action: "delete",
		ExpectedUpdatedAt: shadow.Memory.UpdatedAt, Memory: seam.PalaceMemory{ID: shadow.Memory.ID},
	}); err != nil {
		t.Fatal(err)
	}
	wrong, err := store.MutateMemory(t.Context(), seam.PalaceMemoryMutation{
		CommandID: "agent-wrong-type", Database: "agents", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "worker:b", Content: "name: Note\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CaptureStandingAgent(t.Context(), seam.StandingAgentCapture{
		StandingAgentID: "worker:b", Database: "agents", MemoryID: wrong.Memory.ID,
		ExpectedUpdatedAt: wrong.Memory.UpdatedAt,
	})
	if !errors.As(err, &typed) || typed.Code != seam.CodeAgentUnavailable {
		t.Fatalf("non-agent memory captured as agent: %v", err)
	}
	incomplete, err := store.MutateMemory(t.Context(), seam.PalaceMemoryMutation{
		CommandID: "agent-incomplete", Database: "agents", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "agent_def", Subject: "worker:c", Content: "name: Draft\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CaptureStandingAgent(t.Context(), seam.StandingAgentCapture{
		StandingAgentID: "worker:c", Database: "agents", MemoryID: incomplete.Memory.ID,
		ExpectedUpdatedAt: incomplete.Memory.UpdatedAt,
	})
	if !errors.As(err, &typed) || typed.Code != seam.CodeProtocolUnqualified {
		t.Fatalf("incomplete draft captured for election: %v", err)
	}
}
