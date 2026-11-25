package jobfiles

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// flatFixture writes a data root the way builds before the kind folders left it.
func flatFixture(t *testing.T, commands int) (string, *filestore.Store) {
	t.Helper()
	root := t.TempDir()
	files, err := filestore.New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	put := func(rel string, data []byte) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	envelope := func(rel, id, kind string) {
		raw, _ := json.Marshal(Job{ID: id, Kind: kind, State: StateDone, CreatedAt: time.Now().UTC(), Body: json.RawMessage(`{}`)})
		put(rel, raw)
	}
	for i := 0; i < commands; i++ {
		id := fmt.Sprintf("cmd-%03d", i)
		envelope("jobs/"+id+".json", id, "command")
		put("jobs/"+id+".log", []byte("{}\n"))
	}
	envelope("jobs/kid.json", "kid", "child")
	envelope("jobs/goal1.json", "goal1", "goal")
	put("jobs/goal1.history", []byte("{}\n"))
	envelope("jobs/archive/run1.json", "run1", "dag")
	put("jobs/archive/run1.review", []byte("{}"))
	put("jobs/archive/run1.archived", []byte(`{"archived_at":"2026-11-01T00:00:00Z"}`))
	put("jobs/archive/broken.json", []byte("{not json"))
	put("jobs/archive/orphan.log", []byte("{}\n"))
	return root, files
}

func openLogged(t *testing.T, files *filestore.Store) (*Store, *syncBuffer) {
	t.Helper()
	logs := &syncBuffer{}
	s, err := Open(files, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	return s, logs
}

func mustExist(t *testing.T, root string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s: %v", rel, err)
		}
	}
}

// A flat data root is sorted into kind folders before the store answers anything, the folder with most jobs of one
// kind moved whole; what cannot be told stays and is named; a second start moves nothing and names it again.
func TestFlatLayoutIsSortedIntoKindFoldersOnce(t *testing.T) {
	root, files := flatFixture(t, bulkMinimum+10)
	s, logs := openLogged(t, files)
	mustExist(t, root, "jobs/command/cmd-000.json", "jobs/command/cmd-000.log", "jobs/child/kid.json", "jobs/goal/goal1.json",
		"jobs/goal/goal1.history", "jobs/archive/dag/run1.json", "jobs/archive/dag/run1.review", "jobs/archive/dag/run1.archived",
		"jobs/archive/broken.json", "jobs/archive/orphan.log")
	if jobs, err := s.List("command"); err != nil || len(jobs) != bulkMinimum+10 {
		t.Fatalf("command jobs after the move: %d %v", len(jobs), err)
	}
	if job, archived, err := s.ReadRetained("run1"); err != nil || !archived || job.Kind != "dag" {
		t.Fatalf("archived run after the move: %+v %v %v", job, archived, err)
	}
	if _, err := s.ArchivedAt(t.Context(), "run1"); err != nil {
		t.Fatalf("archive stamp did not move with its job: %v", err)
	}
	done := logs.logLine(t, "jobs layout migration finished")
	if done == nil || done["left_unknown"].(float64) != 2 || done["failed"].(float64) != 0 || done["folder_renames"] == "" {
		t.Fatalf("migration receipt: %v", done)
	}
	if logs.count("job file found in the old flat layout") != 2 {
		t.Fatalf("the two files that cannot be told were not named:\n%s", logs.String())
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(layoutPlanFile))); !os.IsNotExist(err) {
		t.Fatalf("the plan outlived the migration: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, logs2 := openLogged(t, files)
	defer s2.Close()
	again := logs2.logLine(t, "jobs layout migration finished")
	if again == nil || again["moved"].(float64) != 0 || logs2.count("job file found in the old flat layout") != 2 {
		t.Fatalf("second start: %v\n%s", again, logs2.String())
	}
}

// A start that stopped right after jobs/ was renamed aside (jobs/ missing) finishes the same plan at the next start.
func TestInterruptedFolderMoveIsFinished(t *testing.T) {
	root, files := flatFixture(t, bulkMinimum+1)
	plan := &layoutPlan{ActiveKind: "command", Sort: []string{KindFolder("command")}}
	if err := files.WriteJSON(layoutPlanFile, plan); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "jobs"), filepath.Join(root, ".jobs-bulk")); err != nil {
		t.Fatal(err)
	}
	s, logs := openLogged(t, files)
	defer s.Close()
	mustExist(t, root, "jobs/command/cmd-000.json", "jobs/child/kid.json", "jobs/goal/goal1.history", "jobs/archive/dag/run1.json")
	if _, err := os.Stat(filepath.Join(root, ".jobs-bulk")); !os.IsNotExist(err) {
		t.Fatalf("the renamed-aside folder is still there: %v", err)
	}
	if line := logs.logLine(t, "jobs layout migration finished"); line == nil || line["resumed"] != true {
		t.Fatalf("resume not logged: %v", line)
	}
	if job, err := s.Read("kid"); err != nil || job.Kind != "child" {
		t.Fatalf("child after the resumed move: %+v %v", job, err)
	}
}

// A start that stopped between a job's envelope and its sidecar finds the sidecar flat and the envelope in its kind
// folder, and moves the sidecar beside it.
func TestSidecarLeftFlatBesideAMovedEnvelopeIsMoved(t *testing.T) {
	root, files := flatFixture(t, 0)
	if err := os.MkdirAll(filepath.Join(root, "jobs", "goal"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "jobs", "goal1.json"), filepath.Join(root, "jobs", "goal", "goal1.json")); err != nil {
		t.Fatal(err)
	}
	s, _ := openLogged(t, files)
	defer s.Close()
	mustExist(t, root, "jobs/goal/goal1.json", "jobs/goal/goal1.history")
}
