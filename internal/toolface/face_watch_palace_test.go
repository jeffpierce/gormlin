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
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The role watch against a real Palace store, read the way the composition
// reads it: the agents revision token stays put without a write and moves on
// any agents write. An unrelated agents write costs one role read and tells the
// client nothing; Prime narrowing the role's tool list reaches the listening
// client with no request from it.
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
	prime := seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: string(seam.StandingAgentID), OperationID: "watch-test"})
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
		RoleRevision: func(ctx context.Context, _ string) (string, error) { return store.AgentsRevision(ctx) }})
	s.watch.interval = testWatchInterval
	listening := startFace(t, s)
	notified := make(chan struct{}, 8)
	session := connect(t, listening.Address, "", &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { notified <- struct{}{} }}, newRecorder())
	if list, err := session.ListTools(ctx, nil); err != nil || !slices.Equal(toolNames(list), []string{"alpha", "notify"}) {
		t.Fatalf("first list: %v %v", list, err)
	}
	eventually(t, func() bool { return s.watch.reads.Load() >= 3 }, "the watch never read while a client listened")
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
	rolesBefore := roleReads.Load()
	if _, err := store.Set(prime, palace.AgentsDatabase, seam.PalaceMemory{MemoryType: "soul", Subject: "another soul", Content: "unrelated"}); err != nil {
		t.Fatal(err)
	}
	if moved, _ := store.AgentsRevision(ctx); moved == first {
		t.Fatal("an agents write did not move the token")
	}
	eventually(t, func() bool { return roleReads.Load() > rolesBefore }, "the moved token did not make the watch read the role")
	readsNow := s.watch.reads.Load()
	eventually(t, func() bool { return s.watch.reads.Load() >= readsNow+5 }, "the watch stopped ticking")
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
	receipt := logs.waitRecord(t, "tool face tool set reconciled", map[string]any{"trigger": triggerWatch,
		"removed": "[alpha]", "role": "agent:worker"})
	if list, err := session.ListTools(ctx, nil); err != nil || !slices.Equal(toolNames(list), []string{"notify"}) {
		t.Fatalf("re-list after the role edit: %v %v", list, err)
	}
	t.Logf("token read %v each, full role read %v each (%d samples on this test's agents database); role edit reached the client in %v at a %v interval; receipt %v",
		perRead, perRoleRead, samples, latency, testWatchInterval, receipt)
}
