package dag

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestJobsWorkspaceFreezesAcceptedCallerAcrossDelayedTaskAndRollover(t *testing.T) {
	ctx := context.Background()
	f := newWorkspaceDAGFixture(t)
	a, b := t.TempDir(), t.TempDir() // Both deliberately non-Git directories.
	selected := seam.AcceptedWorkspace{ConversationID: f.route.ConversationID, Path: a, Source: "operation"}
	cmd := f.agentCommand(t, selected)
	f.general(t, b)
	f.selector(t, b)
	f.d.resolveWorkspace = func(context.Context, seam.OpaqueID) (seam.ConfigRevision, seam.AcceptedWorkspace, error) {
		t.Fatal("agent workspace re-resolved after acceptance")
		return seam.ConfigRevision{}, seam.AcceptedWorkspace{}, nil
	}
	created, err := f.d.CreateDAG(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	view := f.view(t, created.RunID)
	if view.Workspace == nil || view.Workspace.Selection != selected || view.Workspace.ConfigRevision.String() != "1" {
		t.Fatalf("accepted snapshot changed: %+v", view.Workspace)
	}
	if n, err := f.d.Advance(ctx, created.RunID, 2); err != nil || n != 1 {
		t.Fatalf("initial admission: %d %v", n, err)
	}
	view = f.view(t, created.RunID)
	p, _, err := f.d.OpenWorkProducer(ctx, ctx, created.RunID)
	if err != nil {
		t.Fatal(err)
	}
	first := view.Tasks[0].Attempts[0]
	f.checkWorkspace(t, first.Child.ConversationID, a)
	firstChain := f.accept(t, p, first, first.Child, 1, "", "")
	if firstChain.first.Workspace.Path != a {
		t.Fatal("worker acceptance lost inherited path")
	}
	firstChain.finish(t, firstChain.first, seam.OutcomeCompleted, "controlled first complete")
	firstChain.capture(t, firstChain.first)
	if err = f.d.Reconcile(ctx, created.RunID); err != nil {
		t.Fatal(err)
	}
	if n, err := f.d.Advance(ctx, created.RunID, 2); err != nil || n != 1 {
		t.Fatalf("delayed admission: %d %v", n, err)
	}
	view = f.view(t, created.RunID)
	later := view.Tasks[1].Attempts[0]
	f.checkWorkspace(t, later.Child.ConversationID, a)
	laterChain := f.accept(t, p, later, later.Child, 1, "", "")
	r := laterChain.handoff(t)
	f.checkWorkspace(t, r.Successor.ConversationID, a)
	successor := f.accept(t, p, later, *r.Successor, 2, laterChain.first.OperationID, r.CommandID)
	if successor.first.Workspace.Path != a {
		t.Fatal("successor acceptance fell back to changed General")
	}
	successor.finish(t, successor.first, seam.OutcomeFailed, "")
	successor.capture(t, successor.first)
	if err = f.d.Reconcile(ctx, created.RunID); err != nil {
		t.Fatal(err)
	}
	view = f.view(t, created.RunID)
	if view.Tasks[1].State != "failed" {
		t.Fatal("controlled successor failure not retained")
	}
	if view.Workspace.Selection != selected {
		t.Fatal("run snapshot mutated through worker lifecycle")
	}
}

func TestJobsWorkspaceRetryInheritsFrozenSelection(t *testing.T) {
	ctx := context.Background()
	f := newWorkspaceDAGFixture(t)
	a, b := t.TempDir(), t.TempDir()
	f.selector(t, a)
	cmd := f.command(t)
	cmd.Definition.Tasks = cmd.Definition.Tasks[:1]
	created, err := f.d.CreateDAG(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	f.selector(t, b)
	f.general(t, b)
	if _, err = f.d.Advance(ctx, created.RunID, 1); err != nil {
		t.Fatal(err)
	}
	view := f.view(t, created.RunID)
	first := view.Tasks[0].Attempts[0]
	p, _, err := f.d.OpenWorkProducer(ctx, ctx, created.RunID)
	if err != nil {
		t.Fatal(err)
	}
	chain := f.accept(t, p, first, first.Child, 1, "", "")
	chain.finish(t, chain.first, seam.OutcomeFailed, "")
	chain.capture(t, chain.first)
	if err = f.d.Reconcile(ctx, created.RunID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.d.ControlDAG(ctx, seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(), Action: "retry", RunID: created.RunID, TaskID: view.Tasks[0].TaskID, ExpectedAttemptID: first.AttemptID}); err != nil {
		t.Fatal(err)
	}
	retry := f.view(t, created.RunID).Tasks[0].Attempts[1]
	f.checkWorkspace(t, retry.Child.ConversationID, a)
	if retry.WorkOriginID == first.WorkOriginID {
		t.Fatal("retry reused original work identity")
	}
}

func (f *workspaceDAGFixture) checkWorkspace(t *testing.T, conversation seam.OpaqueID, want string) {
	t.Helper()
	ctx := context.Background()
	selected, err := f.c.ReadConversationWorkspace(ctx, conversation)
	if err != nil || selected.Revision != 1 || selected.Path != want {
		t.Fatalf("worker selector: %+v %v", selected, err)
	}
	_, actual, err := f.m.ResolveWorkspaceSelection(ctx, conversation)
	if err != nil || actual.Path != want || actual.Source != "conversation" || actual.Revision != 1 {
		t.Fatalf("worker resolved workspace: %+v %v", actual, err)
	}
}

func TestJobsGUIWorkspaceCaptureAndReplayUseExistingResolver(t *testing.T) {
	ctx := context.Background()
	f := newWorkspaceDAGFixture(t)
	a := t.TempDir()
	f.selector(t, a)
	cmd := f.command(t)
	created, err := f.d.CreateDAG(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	view := f.view(t, created.RunID)
	_, expected, err := f.m.ResolveWorkspaceSelection(ctx, f.route.ConversationID)
	if err != nil || view.Workspace == nil || view.Workspace.Selection != expected || expected.Path != a || expected.Source != "conversation" {
		t.Fatalf("GUI snapshot: %+v %v", view.Workspace, err)
	}
	f.selector(t, t.TempDir())
	f.general(t, t.TempDir())
	f.d.resolveWorkspace = func(context.Context, seam.OpaqueID) (seam.ConfigRevision, seam.AcceptedWorkspace, error) {
		return seam.ConfigRevision{}, seam.AcceptedWorkspace{}, errors.New("mutable workspace unavailable")
	}
	replay, err := f.d.CreateDAG(ctx, cmd)
	if err != nil || !replay.Replayed || replay.RunID != created.RunID {
		t.Fatalf("workspace checked before exact replay: %+v %v", replay, err)
	}
	if !reflect.DeepEqual(f.view(t, created.RunID).Workspace, view.Workspace) {
		t.Fatal("replay changed captured workspace")
	}
}

func TestJobsGUIWorkspaceWriterRefusesChangedObservedSelector(t *testing.T) {
	ctx := context.Background()
	f := newWorkspaceDAGFixture(t)
	f.selector(t, t.TempDir())
	f.d.resolveWorkspace = func(ctx context.Context, id seam.OpaqueID) (seam.ConfigRevision, seam.AcceptedWorkspace, error) {
		revision, observed, err := f.m.ResolveWorkspaceSelection(ctx, id)
		if err != nil {
			return revision, observed, err
		}
		f.selector(t, t.TempDir())
		return revision, observed, nil
	}
	_, err := f.d.CreateDAG(ctx, f.command(t))
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeCatalogStale {
		t.Fatalf("changed selector was silently adopted: %v", err)
	}
	read, e := f.l.BeginRead(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer read.Close()
	var runs int
	if e = read.QueryRow(ctx, "SELECT count(*) FROM dag_runs").Scan(&runs); e != nil || runs != 0 {
		t.Fatalf("stale workspace committed run: %d %v", runs, e)
	}
}

func TestJobsMissingAndEmptyWorkspaceNeverInventInheritance(t *testing.T) {
	for _, historical := range []bool{false, true} {
		f := newWorkspaceDAGFixture(t)
		ctx := context.Background()
		cmd := f.command(t)
		if historical {
			f.d.resolveWorkspace = nil
		} else {
			cmd = f.agentCommand(t, seam.AcceptedWorkspace{ConversationID: f.route.ConversationID, Source: "boot"})
		}
		created, err := f.d.CreateDAG(ctx, cmd)
		if err != nil {
			t.Fatal(err)
		}
		view := f.view(t, created.RunID)
		if historical && view.Workspace != nil {
			t.Fatal("historical authority invented workspace")
		}
		if !historical && (view.Workspace == nil || view.Workspace.Selection.Path != "") {
			t.Fatal("empty accepted snapshot was replaced")
		}
		if n, err := f.d.Advance(ctx, created.RunID, 1); err != nil || n != 1 {
			t.Fatalf("no-root run was restricted: %d %v", n, err)
		}
		child := f.view(t, created.RunID).Tasks[0].Attempts[0].Child.ConversationID
		read, err := f.l.BeginRead(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var rows int
		err = read.QueryRow(ctx, "SELECT count(*) FROM conversation_workspaces WHERE conversation_id=?", child).Scan(&rows)
		read.Close()
		if err != nil || rows != 0 {
			t.Fatalf("fake empty inherited selector: %d %v", rows, err)
		}
	}
}
