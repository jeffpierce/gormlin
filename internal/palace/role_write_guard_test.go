package palace

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func roleWriterCtx(principal, kind string) context.Context {
	return seam.WithWriter(context.Background(), seam.WriterStamp{Kind: kind, Principal: principal, OperationID: "op"})
}

// Only Prime may write a role's tool list, create a standing agent, or point an
// agent at another role entry; the same writes by any other agent are refused
// with a cause, through both write routes (Set and MutateMemory).
func TestOnlyPrimeWritesRoleToolLists(t *testing.T) {
	s, ctx := agentEntriesStore(t)
	role := saveAgentEntry(t, s, ctx, "role", "worker role", "tools[1]: fs.read\nDo the work.")
	def := saveAgentEntry(t, s, ctx, "agent_def", "agent:worker",
		fmt.Sprintf("name: \"Worker\"\nenabled: true\nrole: %d\n", role))
	other := saveAgentEntry(t, s, ctx, "role", "other role", "No list here.")

	worker := roleWriterCtx("agent:worker", seam.WriterKindLocalGUI)
	prime := seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: string(seam.StandingAgentID), Provenance: "primary_prime_turn", OperationID: "op"})

	widen := seam.PalaceMemory{ID: role, MemoryType: "role", Subject: "worker role", Content: "tools[1]: *\nDo the work."}
	if _, err := s.Set(worker, AgentsDatabase, widen); err == nil || !strings.Contains(err.Error(), string(seam.CodeRoleWriteDenied)) {
		t.Fatalf("worker widened its own tool list through Set: %v", err)
	}
	_, err := s.MutateMemory(worker, seam.PalaceMemoryMutation{CommandID: "c1", Database: AgentsDatabase, Action: "save", Memory: widen})
	if err == nil || !strings.Contains(err.Error(), string(seam.CodeRoleWriteDenied)) {
		t.Fatalf("worker widened its own tool list through MutateMemory: %v", err)
	}
	repoint := seam.PalaceMemory{ID: def, MemoryType: "agent_def", Subject: "agent:worker", Content: fmt.Sprintf("name: \"Worker\"\nenabled: true\nrole: %d\n", other)}
	if _, err := s.Set(worker, AgentsDatabase, repoint); err == nil {
		t.Fatal("worker repointed its agent_def at an unrestricted role")
	}
	mint := seam.PalaceMemory{MemoryType: "agent_def", Subject: "agent:minted", Content: "name: \"Minted\"\nenabled: true\n"}
	if _, err := s.Set(worker, AgentsDatabase, mint); err == nil {
		t.Fatal("worker created a standing agent with no role")
	}
	// Prose edits and unrelated writes by the worker are not role writes.
	prose := seam.PalaceMemory{ID: role, MemoryType: "role", Subject: "worker role", Content: "tools[1]: fs.read\nDo the work, carefully."}
	if _, err := s.Set(worker, AgentsDatabase, prose); err != nil {
		t.Fatalf("worker editing role prose with the list unchanged was refused: %v", err)
	}
	// Prime can do all of it.
	if _, err := s.Set(prime, AgentsDatabase, widen); err != nil {
		t.Fatalf("Prime was refused a tool list edit: %v", err)
	}
	agent, err := s.ReadStandingAgent(ctx, "agent:worker")
	if err != nil || agent == nil || agent.Tools == nil || len(*agent.Tools) != 1 || (*agent.Tools)[0] != "*" {
		t.Fatalf("the agent did not read back Prime's tool list: %+v %v", agent, err)
	}
	if strings.Contains(agent.Instructions, "tools[") {
		t.Fatalf("the tool list line leaked into the instructions: %q", agent.Instructions)
	}
}
