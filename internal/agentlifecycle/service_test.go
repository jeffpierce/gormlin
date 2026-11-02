package agentlifecycle

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type turns struct{ ops []seam.ActiveWorkItem }

func (t turns) ReadActiveWork(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.AgentActivitySnapshot, error) {
	return seam.AgentActivitySnapshot{}, errors.New("unused")
}
func (t turns) ReadAgentWork(context.Context, seam.OpaqueID) (seam.AgentActivitySnapshot, error) {
	return seam.AgentActivitySnapshot{Available: true, Operations: t.ops}, nil
}

type jobs struct{ jobs []seam.CommandJobActivity }

func (j jobs) ReadActiveCommandJobs(context.Context) (seam.CommandJobActivitySnapshot, error) {
	return seam.CommandJobActivitySnapshot{Available: true, Jobs: j.jobs}, nil
}

const helperID seam.OpaqueID = "agent:helper:main"

func fixture(t *testing.T, tr turns, jb jobs) (*Service, *palacestore.Store) {
	t.Helper()
	ctx := context.Background()
	store, err := palacestore.Open(ctx, filepath.Join(t.TempDir(), "palace"), "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.EnsureAgentsDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	host := seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: "test_seed"})
	entry := func(kind string) int64 {
		saved, err := store.Set(host, palacestore.AgentsDatabase, seam.PalaceMemory{MemoryType: kind, Subject: string(helperID) + " " + kind, Content: kind + " text"})
		if err != nil {
			t.Fatal(err)
		}
		return saved.ID
	}
	def := "name: \"Helper\"\nenabled: true\nstanding: true\nsoul: " + strconv.FormatInt(entry("soul"), 10) + "\nrole: " + strconv.FormatInt(entry("role"), 10) + "\nagent_instructions: " + strconv.FormatInt(entry("agent_instructions"), 10) + "\n"
	if _, err := store.Set(host, palacestore.AgentsDatabase, seam.PalaceMemory{MemoryType: "agent_def", Subject: string(helperID), Content: def}); err != nil {
		t.Fatal(err)
	}
	return &Service{Entries: store, Turns: tr, Jobs: jb, Log: slog.New(slog.DiscardHandler)}, store
}

func onRoster(t *testing.T, store *palacestore.Store, id seam.OpaqueID) bool {
	t.Helper()
	agents, refusals, err := store.ListStandingAgents(context.Background())
	if err != nil || len(refusals) != 0 {
		t.Fatalf("list = %v, refusals %v", err, refusals)
	}
	for _, a := range agents {
		if a.StandingAgentID == id {
			return true
		}
	}
	return false
}

func code(err error) (seam.Code, string) {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.Code, typed.UnderlyingCause.Type
	}
	return "", ""
}

// Retire archives the four entries and the agent leaves the roster; restore
// puts all four back and the agent resolves again with its instructions.
func TestRetireRestoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	svc, store := fixture(t, turns{}, jobs{})
	if !onRoster(t, store, helperID) {
		t.Fatal("helper should start on the roster")
	}
	out, err := svc.RetireStandingAgent(ctx, helperID)
	if err != nil || len(out.Entries) != 4 || out.DisplayName != "Helper" {
		t.Fatalf("retire = %+v, %v", out, err)
	}
	if onRoster(t, store, helperID) {
		t.Fatal("retired agent is still on the roster")
	}
	for _, n := range out.Entries {
		m, err := store.Get(ctx, palacestore.AgentsDatabase, n)
		if err != nil || !m.IsArchived {
			t.Fatalf("entry %d archived=%v err=%v", n, m.IsArchived, err)
		}
	}
	retired, err := svc.ListRetiredStandingAgents(ctx)
	if err != nil || len(retired) != 1 || retired[0].StandingAgentID != helperID {
		t.Fatalf("retired list = %+v, %v", retired, err)
	}
	if _, err := svc.RetireStandingAgent(ctx, helperID); err == nil {
		t.Fatal("retiring an already retired agent must be refused")
	}
	back, err := svc.RestoreStandingAgent(ctx, helperID)
	if err != nil || len(back.Entries) != 4 {
		t.Fatalf("restore = %+v, %v", back, err)
	}
	agent, err := store.ReadStandingAgent(ctx, helperID)
	if err != nil || agent == nil || !strings.Contains(agent.Instructions, "agent_instructions text") {
		t.Fatalf("restored agent = %+v, %v", agent, err)
	}
	if retired, _ = svc.ListRetiredStandingAgents(ctx); len(retired) != 0 {
		t.Fatalf("restored agent still listed retired: %+v", retired)
	}
	if _, err := svc.RestoreStandingAgent(ctx, helperID); err == nil {
		t.Fatal("restoring an agent already on the roster must be refused")
	}
}

func TestRetireRefusesPrime(t *testing.T) {
	svc, _ := fixture(t, turns{}, jobs{})
	_, err := svc.RetireStandingAgent(context.Background(), seam.StandingAgentID)
	if c, cause := code(err); c != seam.CodeAgentProtected || cause != "prime_cannot_be_retired" {
		t.Fatalf("err = %v (%s %s)", err, c, cause)
	}
}

func TestRetireRefusesWhileTurnOrJobRunning(t *testing.T) {
	ctx := context.Background()
	op := seam.ActiveWorkItem{OperationID: "op-1", StandingAgentID: helperID, ConversationID: "conv-1", State: seam.ActiveWorkRunning}
	svc, store := fixture(t, turns{ops: []seam.ActiveWorkItem{op}}, jobs{})
	_, err := svc.RetireStandingAgent(ctx, helperID)
	if c, _ := code(err); c != seam.CodeAgentBusy || !strings.Contains(err.Error(), "op-1") {
		t.Fatalf("turn refusal = %v", err)
	}
	job := seam.CommandJobActivity{StandingAgentID: helperID}
	job.JobID = "job-7"
	svc.Turns, svc.Jobs = turns{}, jobs{jobs: []seam.CommandJobActivity{job}}
	_, err = svc.RetireStandingAgent(ctx, helperID)
	if c, _ := code(err); c != seam.CodeAgentBusy || !strings.Contains(err.Error(), "job-7") {
		t.Fatalf("job refusal = %v", err)
	}
	if !onRoster(t, store, helperID) {
		t.Fatal("a refused retire must leave the agent on the roster")
	}
	job.ProcessComplete = true
	svc.Jobs = jobs{jobs: []seam.CommandJobActivity{job}}
	if _, err := svc.RetireStandingAgent(ctx, helperID); err != nil {
		t.Fatalf("a finished job must not block retiring: %v", err)
	}
}
