package goals

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (b *lockedBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.buf.String() }

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		out, err := os.Create(dst)
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, src)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// goalOutcome is what a boot settle leaves of one goal, minus timestamps.
type goalOutcome struct {
	State, Blocker, BlockerCause, EnvState, EnvCause string
	Crashes                                          int
}

func readOutcomes(t *testing.T, jobs *jobfiles.Store, ids []string) map[string]goalOutcome {
	t.Helper()
	out := map[string]goalOutcome{}
	for _, id := range ids {
		job, err := jobs.Read(id)
		if err != nil {
			t.Fatal(err)
		}
		g, err := decodeGoal(job)
		if err != nil {
			t.Fatal(err)
		}
		o := goalOutcome{State: string(g.body.State), EnvState: job.State, EnvCause: job.Cause}
		if g.body.CrashResume != nil {
			o.Crashes = g.body.CrashResume.Count
		}
		if g.body.Blocker != nil {
			o.Blocker, o.BlockerCause = g.body.Blocker.Kind, g.body.Blocker.Cause
		}
		out[id] = o
	}
	return out
}

// The settle on the jobs active set marks exactly the goals the settle over
// every goal file marked, and never reads or rewrites a finished goal.
func TestBootSettleOnTheActiveSetEqualsTheSettleOverEveryGoal(t *testing.T) {
	ctx, rootA := context.Background(), t.TempDir()
	h, err := homestest.Open(t, rootA, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil, nil)
	op := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	var ids []string
	create := func(name string) seam.GoalReceipt {
		t.Helper()
		spec := seam.GoalSpec{Objective: "ship " + name, Steps: []seam.GoalStep{{Text: "one", Status: "pending"}},
			Target: seam.GoalTarget{StandingAgentID: "a1", Original: seam.ConversationCoordinate{ConversationID: seam.OpaqueID("c-" + name), StandingAgentID: "a1", HeadID: "h1"}}}
		r, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID("k-" + name), Action: seam.GoalCreate, Spec: &spec}, op)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		ids = append(ids, string(r.GoalID))
		return r
	}
	apply := func(name string, action seam.GoalAction, r seam.GoalReceipt, mod func(*seam.GoalCommand)) {
		t.Helper()
		cmd := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(string(action) + "-" + name), Action: action, GoalID: r.GoalID, GoalRevision: r.Revision}
		if mod != nil {
			mod(&cmd)
		}
		if _, err := store.ApplyGoal(ctx, cmd, op); err != nil {
			t.Fatalf("%s %s: %v", action, name, err)
		}
	}
	create("active1")
	create("active2")
	paused := create("paused")
	apply("paused", seam.GoalPause, paused, nil)
	done := create("done")
	apply("done", seam.GoalComplete, done, func(c *seam.GoalCommand) { c.Completion = &seam.GoalCompletion{Summary: "done"} })
	stopped := create("stopped")
	apply("stopped", seam.GoalStop, stopped, func(c *seam.GoalCommand) { c.Reason = "enough" })
	// An older build's sweep relabeled a paused goal's envelope as interrupted.
	relabeled := create("relabeled")
	apply("relabeled", seam.GoalPause, relabeled, nil)
	job, err := h.Jobs.Read(string(relabeled.GoalID))
	if err != nil {
		t.Fatal(err)
	}
	job.State = jobfiles.StateInterrupted
	if err := h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	// The previous run had the set opened (a boot that settled), so this boot loads it from its file.
	if _, err := h.Jobs.MarkInterrupted(); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	rootB := t.TempDir()
	copyTree(t, rootA, rootB)
	finished := []string{string(done.GoalID), string(stopped.GoalID)}
	before := map[string][]byte{}
	for _, id := range finished {
		raw, err := os.ReadFile(filepath.Join(rootA, "jobs", KindGoal, id+".json"))
		if err != nil {
			t.Fatal(err)
		}
		before[id] = raw
	}

	// A: the settle on the active set.
	logsA := &lockedBuffer{}
	ha, err := homestest.Open(t, rootA, slog.New(slog.NewJSONHandler(logsA, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	defer ha.Close()
	gotA, err := MarkInterruptedAtBoot(ha, PreviousExit{}, slog.New(slog.NewJSONHandler(logsA, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	// B: the settle over every goal file, the way boot used to do it.
	hb, err := homestest.Open(t, rootB, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer hb.Close()
	all, err := hb.Jobs.List(KindGoal)
	if err != nil {
		t.Fatal(err)
	}
	beforeB := NewStore(hb, nil, nil)
	gotB, now := 0, time.Now().UTC()
	for _, j := range all {
		n, err := beforeB.settleGoalAtBoot(j, PreviousExit{}, now)
		if err != nil {
			t.Fatal(err)
		}
		gotB += n
	}
	if len(all) != len(ids) {
		t.Fatalf("the full list found %d goals, want %d", len(all), len(ids))
	}
	if gotA != gotB {
		t.Fatalf("settle on the set marked %d goals, the settle over all goals %d", gotA, gotB)
	}
	outA, outB := readOutcomes(t, ha.Jobs, ids), readOutcomes(t, hb.Jobs, ids)
	for _, id := range ids {
		if outA[id] != outB[id] {
			t.Fatalf("goal %s: on the set %+v, over all goals %+v", id, outA[id], outB[id])
		}
	}
	if outA[string(relabeled.GoalID)].EnvState != jobfiles.StateHeld {
		t.Fatalf("the relabeled envelope was not re-derived: %+v", outA[string(relabeled.GoalID)])
	}
	for _, id := range finished {
		after, err := os.ReadFile(filepath.Join(rootA, "jobs", KindGoal, id+".json"))
		if err != nil || !bytes.Equal(after, before[id]) {
			t.Fatalf("finished goal %s was rewritten by the boot settle (%v)", id, err)
		}
	}
	text := logsA.String()
	if strings.Contains(text, `"msg":"jobs index built"`) {
		t.Fatalf("the boot settle read the whole jobs folder:\n%s", text)
	}
	var line struct {
		Unfinished int `json:"unfinished_goals"`
		Read       int `json:"read"`
	}
	for _, l := range strings.Split(text, "\n") {
		if strings.Contains(l, `"msg":"goals settled at boot"`) {
			_ = json.Unmarshal([]byte(l), &line)
		}
	}
	if line.Unfinished != 4 { // active1, active2, paused, relabeled
		t.Fatalf("goals settled at boot read %d unfinished goals, want 4 (active1, active2, paused, relabeled):\n%s", line.Unfinished, text)
	}
}

func TestBootSettlementRereadsAnAlreadyControlledGoal(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	s := NewStore(h, nil, nil)
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal", DirectHumanRequest: true}
	spec := seam.GoalSpec{Objective: "retained fixture", Target: seam.GoalTarget{StandingAgentID: "agent",
		Original: seam.ConversationCoordinate{ConversationID: "chat", StandingAgentID: "agent", HeadID: "head"}}}
	created, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, caller)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := h.Jobs.ListUnfinished(KindGoal)
	if err != nil || len(listed) != 1 || listed[0].ID != string(created.GoalID) || listed[0].State != jobfiles.StateRunning {
		t.Fatalf("boot did not list the active goal: %v (%v)", listed, err)
	}
	paused, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause", Action: seam.GoalPause, GoalID: created.GoalID}, caller)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.settleListedGoalAtBoot(seam.OpaqueID(listed[0].ID), PreviousExit{}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	g, err := s.load(paused.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	if g.body.State != seam.GoalPaused || g.revision() != paused.Revision || g.body.CrashResume != nil {
		t.Fatalf("stale boot scan changed goal after Pause: state=%s revision=%d crash=%+v", g.body.State, g.revision(), g.body.CrashResume)
	}
}
