package dagcontrol_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/runartifacts"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolsrunartifacts "github.com/jeffpierce/gormlin/internal/tools/runartifacts"
)

// rigWorkspace gives a rig's runs a git repository, so its workers get
// worktrees, with the real review and run-artifact stores behind them.
type rigWorkspace struct {
	path      string
	artifacts *runartifacts.Store
}

func (w *rigWorkspace) resolver(r *turnRig) dag.WorkspaceResolver {
	if w == nil {
		return nil
	}
	return func(_ context.Context, conversation seam.OpaqueID) (seam.ConfigRevision, seam.AcceptedWorkspace, error) {
		return seam.ConfigRevisionInt(int64(r.configuration.Current().Revision)), seam.AcceptedWorkspace{ConversationID: conversation, Path: w.path, Source: "general"}, nil
	}
}

func (w *rigWorkspace) mount(r *turnRig, registry *tools.Registry) {
	if w == nil {
		return
	}
	reviews := review.NewStore(r.homes, r.store, r.log)
	r.store.SetWorktreeOfferer(reviews)
	w.artifacts = runartifacts.NewStore(r.homes, objects.Store{Root: filepath.Join(r.root, "objects")}, nil, r.store, func() runartifacts.EditorConfig {
		executable, _ := exec.LookPath("git") // stands in for the editor: it is given the retained file and exits
		return runartifacts.EditorConfig{Executable: executable, Arguments: []string{"hash-object"}}
	}, r.log)
	w.artifacts.SetRunSources(runartifacts.OwnedRunSources{Runs: r.store, Reviews: reviews, Log: r.log})
	w.artifacts.SetAttemptWorktreeReader(r.store)
	registry.MustMountFamily(tools.DAGFamily, tools.Member{Prefix: "run_artifacts_", Def: toolsrunartifacts.Definition(), Handler: toolsrunartifacts.Handler(w.artifacts)})
}

func inRepository(t *testing.T) rigOption {
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=w", "-c", "user.email=w@example.invalid"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "--quiet", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".reviewtmp/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "--", ".gitignore")
	git("commit", "--quiet", "-m", "base")
	return func(r *turnRig) { r.workspace = &rigWorkspace{path: repo} }
}

// gormlin_bugs:474: a reviewer kept its evidence in a folder git ignores, and
// the folder went away with its worktree. What it attaches to the run stays.
func TestAttachedIgnoredFileOutlivesTheWorktree(t *testing.T) {
	r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{"check": {
		{calls: []seam.ToolCall{call("dag", `{"action":"run_artifacts_publish","intent":"repro","files":[{"path":".reviewtmp/repro.txt","location_intent":"workspace"}]}`)}},
		{calls: []seam.ToolCall{complete("Attached the repro.")}},
		{text: "Done."},
	}}, inRepository(t), fullAccess)
	worktree := make(chan string, 1)
	r.provider.onTurn = func(turn turnSeen) {
		if turn.key != "check" {
			return
		}
		snapshot, err := r.store.QueryDAG(r.ctx, seam.DAGQuery{RunID: turn.origin.Work.Producer.ResourceID})
		if err != nil {
			t.Error(err)
			return
		}
		dir := snapshot.Run.Tasks[0].Attempts[0].Worktree.Path
		for name, text := range map[string]string{"repro.txt": "the evidence", "scratch.txt": "left behind"} {
			if err := os.MkdirAll(filepath.Join(dir, ".reviewtmp"), 0o700); err != nil {
				t.Error(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".reviewtmp", name), []byte(text), 0o600); err != nil {
				t.Error(err)
			}
		}
		worktree <- dir
	}
	id := r.submit(seam.DAGTaskSpec{Key: "check"})
	r.untilState(id, "check", "completed")
	r.until("the worktree to be settled", func() bool { return r.task(id, "check").Attempts[0].Worktree.State == "empty" })
	if _, err := os.Stat(<-worktree); !os.IsNotExist(err) {
		t.Fatalf("the empty worktree is still there: %v", err)
	}
	if input := r.provider.seen("check")[0].input; !strings.Contains(input, "\n\nFiles that git ignores are deleted with your git worktree; attach what others need with dag run_artifacts_publish.\n\n") {
		t.Fatalf("the brief does not say what happens to ignored files: %q", input)
	}
	if !strings.Contains(r.logs.String(), `msg="worktree discarded with its unused branch"`) || !strings.Contains(r.logs.String(), "ignored_files_removed=2") {
		t.Fatal("the log does not say how many ignored files went with the worktree")
	}
	reply, err := r.workspace.artifacts.QueryRunArtifacts(r.ctx, r.endpoint, seam.RunArtifactsQuery{RunID: id})
	if err != nil {
		t.Fatal(err)
	}
	var file *seam.RunArtifactFile
	for i := range reply.Files {
		if filepath.Base(reply.Files[i].Path) == "repro.txt" {
			file = &reply.Files[i]
		}
	}
	if file == nil {
		t.Fatalf("the run does not list the attached file: %+v, issues %+v", reply.Files, reply.Issues)
	}
	opened, err := r.workspace.artifacts.OpenRunArtifact(r.ctx, r.endpoint, seam.RunArtifactsOpenCommand{CommandID: seam.NewOpaqueID(), RunID: id,
		SnapshotID: reply.SnapshotID, ArtifactID: file.ArtifactID, SourceID: file.Action.SourceID, Action: "open"})
	if err != nil || opened.State != "launched" {
		t.Fatalf("open = %+v, %v", opened, err)
	}
	if kept, err := os.ReadFile(opened.Path); err != nil || string(kept) != "the evidence" {
		t.Fatalf("kept %q, %v", kept, err)
	}
}
