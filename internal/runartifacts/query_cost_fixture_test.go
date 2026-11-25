package runartifacts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// costShape is the size of a run the artifact read is measured against: its
// tasks and their changed files, the run's command jobs, and the other job
// files a long-lived profile keeps in the same jobs folder.
type costShape struct {
	Tasks, FilesPerTask, RunCommandJobs, OtherJobFiles, FileBytes int
}

type costFixture struct {
	store  *Store
	runs   *dag.Store
	homes  *homes.Homes
	repo   string
	run    seam.OpaqueID
	paths  []string
	shape  costShape
	review *review.Store
	logs   lockedBuffer
}

// lockedBuffer is a log destination tests read while the store writes.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

const costRun seam.OpaqueID = "cost-run"

type costAgentNames struct{}

func (costAgentNames) ReadDAGAgents(_ context.Context, ids []seam.OpaqueID) (uint64, []seam.DAGAgentSummary, error) {
	rows := make([]seam.DAGAgentSummary, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, seam.DAGAgentSummary{StandingAgentID: id, DisplayName: "Agent " + string(id)})
	}
	return 1, rows, nil
}

func costGit(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.autocrlf=false", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func costText(seed string, size int) []byte {
	var b bytes.Buffer
	for i := 0; b.Len() < size; i++ {
		fmt.Fprintf(&b, "// %s line %04d: the quick brown fox jumps over the lazy dog\n", seed, i)
	}
	return b.Bytes()
}

func costDigest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

func costImage(data []byte) review.FileImage {
	return review.FileImage{Exists: true, Mode: "100644", SHA256: costDigest(data), Content: data}
}

// newCostFixture writes a git repository whose even tasks have uncommitted
// changes and odd tasks landed commits, a DAG run with one publication per
// task, the run's review file with every task's changeset (full file images,
// as the review book keeps them), the run's command jobs, and other job files.
func newCostFixture(t testing.TB, shape costShape) *costFixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(filepath.Join(root, "data"), log)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	costGit(t, repo, "init", "-q")
	f := &costFixture{homes: h, repo: repo, run: costRun, shape: shape}
	before := map[string][]byte{}
	after := map[string][]byte{}
	for task := 0; task < shape.Tasks; task++ {
		for file := 0; file < shape.FilesPerTask; file++ {
			path := fmt.Sprintf("pkg%02d/file%02d.go", task, file)
			before[path] = costText(path+" before", shape.FileBytes)
			after[path] = costText(path+" after", shape.FileBytes)
			f.paths = append(f.paths, path)
			if err := os.MkdirAll(filepath.Join(repo, filepath.Dir(path)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(repo, filepath.FromSlash(path)), before[path], 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	costGit(t, repo, "add", "-A")
	costGit(t, repo, "commit", "-q", "-m", "base")
	base := costGit(t, repo, "rev-parse", "HEAD")
	for task := 1; task < shape.Tasks; task += 2 {
		for file := 0; file < shape.FilesPerTask; file++ {
			path := fmt.Sprintf("pkg%02d/file%02d.go", task, file)
			if err := os.WriteFile(filepath.Join(repo, filepath.FromSlash(path)), after[path], 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	costGit(t, repo, "add", "-A")
	costGit(t, repo, "commit", "-q", "-m", "landed")
	landed := costGit(t, repo, "rev-parse", "HEAD")
	for task := 0; task < shape.Tasks; task += 2 {
		for file := 0; file < shape.FilesPerTask; file++ {
			path := fmt.Sprintf("pkg%02d/file%02d.go", task, file)
			if err := os.WriteFile(filepath.Join(repo, filepath.FromSlash(path)), after[path], 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	created := time.Now().UTC().Add(-time.Hour)
	var publications []json.RawMessage
	for task := 0; task < shape.Tasks; task++ {
		path := fmt.Sprintf("pkg%02d/file00.go", task)
		rec := publicationRecord{ID: seam.OpaqueID(fmt.Sprintf("pub-%02d", task)), Principal: "p", Run: costRun,
			Task: seam.OpaqueID(fmt.Sprintf("task-%02d", task)), Attempt: seam.OpaqueID(fmt.Sprintf("attempt-%02d", task)), Created: created,
			Versions: []versionRecord{{ID: seam.OpaqueID(fmt.Sprintf("version-%02d", task)), LocationID: canonicalLocationID(repo, "workspace", path),
				Intent: "workspace", Repository: repo, Path: path, Digest: costDigest(after[path]), Media: "text/plain", Size: int64(len(after[path])), Created: created}}}
		raw, _ := json.Marshal(rec)
		publications = append(publications, raw)
	}
	body, _ := json.Marshal(map[string]any{"run_id": costRun, "principal": "p", "state": "running", "revision": 7,
		"created_at": created.Format(time.RFC3339Nano), "title": "cost fixture", "run_publications": publications})
	if err := h.Jobs.Write(jobfiles.Job{ID: string(costRun), Kind: "dag", State: jobfiles.StateRunning, CreatedAt: created, Body: body}); err != nil {
		t.Fatal(err)
	}
	f.writeReviewFile(t, base, landed, before, after, created)
	f.writeCommandJobs(t, created)
	objectStore := objects.Store{Root: filepath.Join(root, "objects")}
	f.runs, err = dag.NewStore(dag.StoreConfig{Homes: h, Conversations: conversation.NewStore(h, log), Configuration: config.NewAuthority(config.Config{}, log), Objects: &objectStore, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	f.review = review.NewStore(h, f.runs, log)
	f.store = NewStore(h, objectStore, nil, nil, nil, log)
	f.store.SetRunSources(OwnedRunSources{Runs: f.runs, Reviews: f.review, Log: log})
	f.store.SetAgentNameReader(costAgentNames{})
	f.store.setTranscriptIssues(costRun, nil)
	f.store.log = slog.New(slog.NewTextHandler(&f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	_ = ctx
	return f
}

// query reads the run's current catalog as the page does.
func (f *costFixture) query(t testing.TB, refresh bool) seam.RunArtifactsReply {
	t.Helper()
	reply, err := f.store.QueryRunArtifacts(context.Background(), seam.SurfaceEndpoint{PrincipalID: "p"}, seam.RunArtifactsQuery{RunID: costRun, Refresh: refresh})
	if err != nil {
		t.Fatal(err)
	}
	return reply
}

// lastRead is the last catalog read line the store logged.
func (f *costFixture) lastRead() string {
	lines := strings.Split(strings.TrimSpace(f.logs.String()), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "run artifact catalog read") {
			return lines[i]
		}
	}
	return ""
}
