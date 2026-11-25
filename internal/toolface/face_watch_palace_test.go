package toolface

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The role watch against a real Palace store, woken and read the way the
// composition wires it: the Palace raises its agents subscribers after each
// agents write, and the revision token stays put without a write. A listening
// client with no change costs no reads; a write to another database wakes
// nothing; an unrelated agents write costs one role read and tells the client
// nothing; Prime narrowing the role's tool list reaches the listening client
// promptly with no request from it.
func TestWatch_RealPalaceRoleEdit(t *testing.T) {
	ctx := context.Background()
	store, err := palace.Open(ctx, t.TempDir(), "global", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.EnsureAgentsDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	// Prime's own turn as the Palace tool stamps it (tools.WithPrimeProvenance): the role guard
	// refuses a Prime principal with no host verdict (gormlin_bugs:258).
	prime := seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: string(seam.StandingAgentID),
		Provenance: "primary_prime_turn", OperationID: "watch-test"})
	role, err := store.Set(prime, palace.AgentsDatabase, seam.PalaceMemory{MemoryType: "role", Subject: "worker role",
		Content: "tools[2]: alpha,notify\nDo the work."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Set(prime, palace.AgentsDatabase, seam.PalaceMemory{MemoryType: "agent_def", Subject: "agent:worker",
		Content: fmt.Sprintf("name: \"Worker\"\nenabled: true\nrole: %d\n", role.ID)}); err != nil {
		t.Fatal(err)
	}

	var roleReads atomic.Int64
	logs := &syncBuffer{}
	face := seam.FaceConfig{ID: "worker-face", Label: "worker-face", Families: []string{"alpha", "notify"}}
	s := New(Options{Name: "gormlin-palace", Version: "test", Label: face.Identity(), FaceID: face.ID,
		Registry: faceRegistry(fakeFamily{name: "alpha"}, notifyFamily), Policy: NewPolicy(face, face.Families),
		ReadPermissionTier: fullPermissionTierReader(), Role: "agent:worker", Families: face.Families, Log: logs.logger(),
		RoleTools: func(ctx context.Context, name string, registry *tools.Registry) (*tools.AdmittedTools, error) {
			roleReads.Add(1)
			def, err := store.ReadStandingAgent(ctx, seam.OpaqueID(name))
			if err != nil || def == nil || def.Tools == nil {
				return nil, fmt.Errorf("role %s unreadable: %v", name, err)
			}
			return tools.ResolveServedAdmitted(name, *def.Tools, registry.Definitions())
		},
		RoleRevision: func(ctx context.Context, _ string) (string, error) { return store.AgentsRevision(ctx) },
		RoleChanges:  func(string) *statewatch.Signal { return store.SubscribeAgents() }})
	listening := startFace(t, s)
	notified := make(chan struct{}, 8)
	session := connect(t, listening.Address, "", &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { notified <- struct{}{} }}, newRecorder())
	if list, err := session.ListTools(ctx, nil); err != nil || !slices.Equal(toolNames(list), []string{"alpha", "notify"}) {
		t.Fatalf("first list: %v %v", list, err)
	}
	eventually(t, func() bool { return s.watch.reads.Load() == 1 }, "the watch did not read when the client connected")
	quietFor(t, quietWindow, "a client listened and nothing changed, yet the watch read", &roleReads, &s.watch.reads)
	if _, err := store.Set(prime, "global", seam.PalaceMemory{MemoryType: "note", Subject: "elsewhere", Content: "not an agent"}); err != nil {
		t.Fatal(err)
	}
	quietFor(t, quietWindow, "a write to another database woke the watch", &roleReads, &s.watch.reads)
	for len(notified) > 0 {
		<-notified
	}

	first, _ := store.AgentsRevision(ctx)
	if again, _ := store.AgentsRevision(ctx); again != first || first == "" {
		t.Fatalf("the token moved with no write: %q then %q", first, again)
	}
	const samples = 200
	started := time.Now()
	for range samples {
		if _, err := store.AgentsRevision(ctx); err != nil {
			t.Fatal(err)
		}
	}
	perRead := time.Since(started) / samples
	started = time.Now()
	for range samples {
		if _, err := store.ReadStandingAgent(ctx, "agent:worker"); err != nil {
			t.Fatal(err)
		}
	}
	perRoleRead := time.Since(started) / samples

	// An unrelated agents write: the token moves, the watch reads the role once,
	// finds nothing moved, and the client hears nothing.
	reconciled := len(logs.records("tool face tool set reconciled"))
	rolesBefore, readsBefore := roleReads.Load(), s.watch.reads.Load()
	if _, err := store.Set(prime, palace.AgentsDatabase, seam.PalaceMemory{MemoryType: "soul", Subject: "another soul", Content: "unrelated"}); err != nil {
		t.Fatal(err)
	}
	if moved, _ := store.AgentsRevision(ctx); moved == first {
		t.Fatal("an agents write did not move the token")
	}
	eventually(t, func() bool { return roleReads.Load() > rolesBefore && s.watch.reads.Load() > readsBefore },
		"the agents write did not make the watch read the role")
	quietFor(t, quietWindow, "the watch kept reading after one agents write", &roleReads, &s.watch.reads)
	if got := roleReads.Load() - rolesBefore; got != 1 {
		t.Fatalf("one unrelated write cost %d role reads, want 1", got)
	}
	if len(logs.records("tool face tool set reconciled")) != reconciled || len(notified) != 0 {
		t.Fatal("an unrelated agents write changed the tool set or told the client")
	}

	// Prime narrows the role's tool list.
	editedAt := time.Now()
	if _, err := store.Set(prime, palace.AgentsDatabase, seam.PalaceMemory{ID: role.ID, MemoryType: "role", Subject: "worker role",
		Content: "tools[1]: notify\nDo the work."}); err != nil {
		t.Fatal(err)
	}
	within(t, notified, "the listening client was not told about the role edit")
	latency := time.Since(editedAt)
	if latency > promptBound {
		t.Fatalf("the role edit took %v to reach the client; the bound is %v", latency, promptBound)
	}
	receipt := logs.waitRecord(t, "tool face tool set reconciled", map[string]any{"trigger": triggerWatch,
		"removed": "[alpha]", "role": "agent:worker"})
	if list, err := session.ListTools(ctx, nil); err != nil || !slices.Equal(toolNames(list), []string{"notify"}) {
		t.Fatalf("re-list after the role edit: %v %v", list, err)
	}
	t.Logf("token read %v each, full role read %v each (%d samples on this test's agents database); role edit reached the client in %v (bound %v); watch reads %d; receipt %v",
		perRead, perRoleRead, samples, latency, promptBound, s.watch.reads.Load(), receipt)
}
