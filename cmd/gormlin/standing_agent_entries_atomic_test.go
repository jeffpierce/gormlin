package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type agentSeedDenyNetwork struct{}

func (agentSeedDenyNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("synthetic agent seed witness denies network")
}

// This witness runs the actual boot callers against temporary Palace files.
// No app startup, profile, provider, listener or real seed is involved.
func TestAgentSeedAtomicFailureRecoveryWitness(t *testing.T) {
	transport, client := http.DefaultTransport, http.DefaultClient
	http.DefaultTransport = agentSeedDenyNetwork{}
	http.DefaultClient = &http.Client{Transport: agentSeedDenyNetwork{}}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = transport, client })
	for _, boundary := range []string{"snapshot", "journal-reset"} {
		t.Run(boundary, func(t *testing.T) {
			ctx, dir, store, log, logs := seedWitnessStore(t)
			release := seedWitnessBlock(t, dir, boundary)
			ensureStandingAgentEntries(ctx, store, log)
			if !strings.Contains(logs.String(), "persistence could not be confirmed on disk") {
				t.Fatalf("failure cause missing: %s", logs)
			}
			release()
			store = seedWitnessReopen(t, ctx, dir, log)
			want := 0
			if boundary == "journal-reset" {
				want = 4 // snapshot landed as one complete bundle
			}
			seedWitnessCount(t, ctx, store, want)
			ensureStandingAgentEntries(ctx, store, log)
			seedWitnessCount(t, ctx, store, 4)
			first, err := store.ReadStandingAgent(ctx, seam.StandingAgentID)
			if err != nil || first == nil || first.SoulEntry == 0 || first.RoleEntry == 0 || first.InstructionsEntry == 0 {
				t.Fatalf("incomplete seeded agent: %+v %v", first, err)
			}
			ensureStandingAgentEntries(ctx, store, log)
			store = seedWitnessReopen(t, ctx, dir, log)
			seedWitnessCount(t, ctx, store, 4)
			second, err := store.ReadStandingAgent(ctx, seam.StandingAgentID)
			if err != nil || second.AgentDefEntry != first.AgentDefEntry || second.SoulEntry != first.SoulEntry {
				t.Fatalf("retry changed identities: %+v %v", second, err)
			}
			t.Logf("boundary=%s reopened_rows=%d retry_rows=4 def=%d soul=%d role=%d instructions=%d", boundary, want,
				second.AgentDefEntry, second.SoulEntry, second.RoleEntry, second.InstructionsEntry)
		})
	}
}

func TestAgentConversionAtomicFailureRecoveryWitness(t *testing.T) {
	transport, client := http.DefaultTransport, http.DefaultClient
	http.DefaultTransport = agentSeedDenyNetwork{}
	http.DefaultClient = &http.Client{Transport: agentSeedDenyNetwork{}}
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient = transport, client })
	for _, boundary := range []string{"snapshot", "journal-reset"} {
		t.Run(boundary, func(t *testing.T) {
			ctx, dir, store, log, logs := seedWitnessStore(t)
			old, err := store.Set(ctx, palacestore.AgentsDatabase, seam.PalaceMemory{MemoryType: "agent_def",
				Subject: "agent:fixture:main", Content: "name: Fixture\ninstructions: \"fixture instruction text\"\n",
				Keywords: []string{"keep-key"}, Tags: []string{"keep-tag"}, Foundational: true})
			if err != nil {
				t.Fatal(err)
			}
			entry, err := store.Get(ctx, palacestore.AgentsDatabase, old.ID)
			if err != nil {
				t.Fatal(err)
			}
			release := seedWitnessBlock(t, dir, boundary)
			convertOldShapeAgentDef(ctx, store, entry, log)
			if !strings.Contains(logs.String(), "not converted") {
				t.Fatalf("missing failed conversion receipt: %s", logs)
			}
			release()
			store = seedWitnessReopen(t, ctx, dir, log)
			want := 1
			if boundary == "journal-reset" {
				want = 2
			}
			seedWitnessCount(t, ctx, store, want)
			convertOldShapeAgentDefs(ctx, store, log)
			convertOldShapeAgentDefs(ctx, store, log)
			store = seedWitnessReopen(t, ctx, dir, log)
			seedWitnessCount(t, ctx, store, 2)
			converted, err := store.Get(ctx, palacestore.AgentsDatabase, old.ID)
			if err != nil || !converted.Foundational || len(converted.Tags) != 1 || converted.Tags[0] != "keep-tag" ||
				len(converted.Keywords) != 1 || converted.Keywords[0] != "keep-key" ||
				!strings.Contains(converted.Content, "agent_instructions:") || strings.Contains(converted.Content, "\ninstructions:") {
				t.Fatalf("conversion lost data or kept old shape: %+v %v", converted, err)
			}

			_, _, stale := store.SaveAgentEntries(ctx, seam.PalaceMemory{ID: old.ID, MemoryType: "agent_def", Subject: entry.Subject,
				Content: "name: Stale\n"}, map[string]string{"agent_instructions": "must not persist"}, entry.UpdatedAt.UTC().Format(time.RFC3339Nano))
			if stale == nil {
				t.Fatal("stale conversion overwritten current definition")
			}
			seedWitnessCount(t, ctx, store, 2)
			t.Logf("boundary=%s reopened_rows=%d retry_rows=2 stable_def=%d preserved_metadata=true stale_children=0", boundary, want, old.ID)
		})
	}
}

func seedWitnessStore(t *testing.T) (context.Context, string, *palacestore.Store, *slog.Logger, *bytes.Buffer) {
	t.Helper()
	ctx := seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: "synthetic-agent-bundle"})
	dir, logs := t.TempDir(), new(bytes.Buffer)
	log := slog.New(slog.NewTextHandler(logs, nil))
	store := seedWitnessReopen(t, ctx, dir, log)
	if err := store.EnsureAgentsDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	return ctx, dir, store, log, logs
}

func seedWitnessReopen(t *testing.T, ctx context.Context, dir string, log *slog.Logger) *palacestore.Store {
	t.Helper()
	store, err := palacestore.Open(ctx, dir, "main", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// seedWitnessBlock makes the boundary's rename fail: it holds open, without
// delete sharing, the file that rename replaces (agents.gob for the snapshot,
// agents.gob.wal for the journal reset). A directory at the old fixed temp
// name no longer blocks anything: every checkpoint and journal write now uses
// a temp of its own (palace_temp_names.go). The returned func releases it.
func seedWitnessBlock(t *testing.T, dir, boundary string) func() {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("an open file stops a rename over it only on Windows")
	}
	name := "agents.gob"
	if boundary == "journal-reset" {
		name = "agents.gob.wal"
	}
	held, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	release := func() { _ = held.Close() }
	t.Cleanup(release)
	return release
}

func seedWitnessCount(t *testing.T, ctx context.Context, store *palacestore.Store, want int) {
	t.Helper()
	view, err := store.AcquireView(ctx, palacestore.AgentsDatabase)
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()
	if got := view.MemoryCount(); got != want {
		t.Fatalf("durable rows=%d want=%d", got, want)
	}
}
