package palace

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func agentEntriesStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "palace"), "main", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.EnsureAgentsDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	return s, ctx
}

func saveAgentEntry(t *testing.T, s *Store, ctx context.Context, memoryType, subject, content string) int64 {
	t.Helper()
	saved, err := s.Set(ctx, AgentsDatabase, seam.PalaceMemory{MemoryType: memoryType, Subject: subject, Content: content})
	if err != nil {
		t.Fatal(err)
	}
	return saved.ID
}

// The project lead, 2026-10-27: "It takes a soul entry, a role entry, and
// agent_instructions entry, no hashes, no nothing". The agent is read from
// exactly those entries, as they are right now.
func TestStandingAgentIsItsThreeEntries(t *testing.T) {
	s, ctx := agentEntriesStore(t)
	soul := saveAgentEntry(t, s, ctx, "soul", "prime soul", "SOUL TEXT")
	role := saveAgentEntry(t, s, ctx, "role", "prime role", "ROLE TEXT")
	instructions := saveAgentEntry(t, s, ctx, "agent_instructions", "prime instructions", "INSTRUCTION TEXT")
	def := saveAgentEntry(t, s, ctx, "agent_def", "agent:prime:main",
		fmt.Sprintf("name: \"Prime\"\nenabled: true\nstanding: true\nsoul: %d\nrole: %d\nagent_instructions: %d\n", soul, role, instructions))

	agent, err := s.ReadStandingAgent(ctx, "agent:prime:main")
	if err != nil || agent == nil {
		t.Fatalf("agent = %+v, %v", agent, err)
	}
	if agent.AgentDefEntry != def || agent.SoulEntry != soul || agent.RoleEntry != role || agent.InstructionsEntry != instructions || !agent.Standing || agent.DisplayName != "Prime" {
		t.Fatalf("entry numbers or flags wrong: %+v", agent)
	}
	if agent.Instructions != "Soul:\nSOUL TEXT\n\nRole:\nROLE TEXT\n\nAgent instructions:\nINSTRUCTION TEXT" {
		t.Fatalf("instructions = %q", agent.Instructions)
	}
	// Editing the soul entry changes the very next read. Nothing was pinned.
	if _, err := s.Set(ctx, AgentsDatabase, seam.PalaceMemory{ID: soul, MemoryType: "soul", Subject: "prime soul", Content: "NEW SOUL"}); err != nil {
		t.Fatal(err)
	}
	agent, err = s.ReadStandingAgent(ctx, "agent:prime:main")
	if err != nil || !strings.HasPrefix(agent.Instructions, "Soul:\nNEW SOUL\n") {
		t.Fatalf("edited soul not read: %q %v", agent.Instructions, err)
	}
	if missing, err := s.ReadStandingAgent(ctx, "agent:nobody:main"); missing != nil || err != nil {
		t.Fatalf("an agent without an agent_def should read as nil: %+v %v", missing, err)
	}
}

func TestStandingAgentErrorsNameTheEntry(t *testing.T) {
	s, ctx := agentEntriesStore(t)
	def := saveAgentEntry(t, s, ctx, "agent_def", "agent:prime:main", "name: \"Prime\"\nsoul: 999\n")
	_, err := s.ReadStandingAgent(ctx, "agent:prime:main")
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("agent_def #%d", def)) || !strings.Contains(err.Error(), "soul entry #999") {
		t.Fatalf("missing entry not named: %v", err)
	}
	second := seedUnguardedAgentDef(t, s, "agent:prime:main", "name: \"Prime again\"\n")
	_, err = s.ReadStandingAgent(ctx, "agent:prime:main")
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("#%d", def)) || !strings.Contains(err.Error(), fmt.Sprintf("#%d", second)) {
		t.Fatalf("duplicate agent_def entries not named: %v", err)
	}
}

// A New agent saved under an id that already has an agent_def made both
// unavailable. Every write path refuses the second one; editing the existing
// one and archiving it still work.
func TestSecondAgentDefForOneIDIsRefused(t *testing.T) {
	s, ctx := agentEntriesStore(t)
	def := saveAgentEntry(t, s, ctx, "agent_def", "agent:worker:main", "name: \"Worker\"\n")
	second := seam.PalaceMemory{MemoryType: "agent_def", Subject: "agent:worker:main", Content: "name: \"Worker again\"\n"}
	if _, err := s.Set(ctx, AgentsDatabase, second); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("#%d", def)) {
		t.Fatalf("Set made a second agent_def: %v", err)
	}
	mutation := seam.PalaceMemoryMutation{CommandID: "second-agent-def", Database: AgentsDatabase, Action: "save", Memory: second}
	if _, err := s.MutateMemory(ctx, mutation); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("#%d", def)) {
		t.Fatalf("MutateMemory made a second agent_def: %v", err)
	}
	other := saveAgentEntry(t, s, ctx, "agent_def", "agent:other:main", "name: \"Other\"\n")
	if _, err := s.Set(ctx, AgentsDatabase, seam.PalaceMemory{ID: other, MemoryType: "agent_def", Subject: "agent:worker:main", Content: "name: \"Other\"\n"}); err == nil {
		t.Fatal("renaming an agent_def onto an existing agent id was allowed")
	}
	if _, err := s.Set(ctx, AgentsDatabase, seam.PalaceMemory{ID: def, MemoryType: "agent_def", Subject: "agent:worker:main", Content: "name: \"Worker renamed\"\n"}); err != nil {
		t.Fatalf("editing the one agent_def was refused: %v", err)
	}
	if _, err := s.Set(ctx, AgentsDatabase, seam.PalaceMemory{ID: def, MemoryType: "agent_def", Subject: "agent:worker:main", Content: "name: \"Worker renamed\"\n", Archived: true}); err != nil {
		t.Fatalf("archiving the agent_def was refused: %v", err)
	}
	if _, err := s.Set(ctx, AgentsDatabase, second); err != nil {
		t.Fatalf("a new agent_def after the old one was archived was refused: %v", err)
	}
}

// seedUnguardedAgentDef stores an agent_def the way writes landed before a
// second one was refused, so data written then still reads as a duplicate.
func seedUnguardedAgentDef(t *testing.T, s *Store, subject, content string) int64 {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err := s.readExistingEngineLocked(AgentsDatabase)
	if err != nil {
		t.Fatal(err)
	}
	candidate := cloneSnapshot(engine)
	id, err := allocateMemoryID(candidate)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	memory := Memory{ID: id, CreatedAt: now, UpdatedAt: now, MemoryType: "agent_def", Subject: subject, Content: content}
	candidate.Memories[id] = &memory
	if err := s.appendMemoryJournalLocked(AgentsDatabase, engine, candidate, journalFrame{Action: "save", Memory: memory}); err != nil {
		t.Fatal(err)
	}
	return id
}
