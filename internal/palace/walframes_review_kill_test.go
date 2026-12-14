//go:build !palacescale

package palace

// walframes_review_kill_test.go — walframes review (gormlin_bugs:580 cost 3):
// a real process kill, not a fault hook. A child copy of this test binary
// writes every state frame kind, then is killed (TerminateProcess on Windows)
// right after an acknowledged append of each kind, and at each stage of an
// off-lock checkpoint. At the kill point the child holds the Store lock, so
// nothing changes after it writes the image of the engine it had published;
// the parent reopens the files the dead process left and wants exactly that.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/gob"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWalframesReviewKill(t *testing.T) {
	if os.Getenv("WFREVIEW_CHILD_DIR") != "" {
		t.Skip("child process")
	}
	modes := []string{"append:embed", "append:auto_embed", "append:index_run", "append:graph",
		"checkpoint:encoded", "checkpoint:renamed", "checkpoint:journal_swapped"}
	for _, mode := range modes {
		t.Run(strings.ReplaceAll(mode, ":", "_"), func(t *testing.T) {
			dir, expected := t.TempDir(), filepath.Join(t.TempDir(), "expected.gob")
			cmd := exec.Command(os.Args[0], "-test.run=^TestWalframesReviewKillChild$", "-test.count=1", "-test.v")
			cmd.Env = append(os.Environ(), "WFREVIEW_CHILD_DIR="+dir, "WFREVIEW_CHILD_MODE="+mode, "WFREVIEW_CHILD_EXPECTED="+expected)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			lines := make(chan string, 64)
			go func() {
				sc := bufio.NewScanner(stdout)
				for sc.Scan() {
					lines <- sc.Text()
				}
				close(lines)
			}()
			at, timeout := "", time.After(90*time.Second)
		wait:
			for {
				select {
				case line, ok := <-lines:
					if !ok {
						break wait
					}
					if strings.HasPrefix(line, "WFREVIEW-AT ") {
						at = line
						break wait
					}
				case <-timeout:
					break wait
				}
			}
			killErr := cmd.Process.Kill()
			waitErr := cmd.Wait()
			go func() {
				for range lines {
				}
			}()
			if at == "" {
				t.Fatalf("child never reached %s (kill %v, wait %v); stderr tail:\n%s", mode, killErr, waitErr, tail(stderr.String(), 3000))
			}
			disk := reviewDiskState(t, dir)
			raw, err := os.ReadFile(expected)
			if err != nil {
				t.Fatal(err)
			}
			var want snapshotData
			if err := gob.NewDecoder(bytes.NewReader(raw)).Decode(&want); err != nil {
				t.Fatal(err)
			}
			got, reopenLog := reopenImage(t, dir)
			if !reflect.DeepEqual(got, &want) {
				t.Fatalf("%s: the files the killed process left reopen to a different engine: %s differs\n%s", mode, firstEngineDifference(got, &want), disk)
			}
			vectors := 0
			for _, m := range want.Memories {
				if len(m.Vector) > 0 {
					vectors++
				}
			}
			t.Logf("%s: killed (wait=%v) at %q; on disk %s; reopened exactly: seq=%d memories=%d vectors=%d auto_jobs=%d receipts=%d index_runs=%d; reopen ERROR/WARN lines=%d",
				mode, waitErr, at, disk, want.AppliedWALSequence, len(want.Memories), vectors, len(want.AutoEmbeds), len(want.EmbeddingReceipts),
				len(want.IndexRuns), strings.Count(reopenLog, "level=ERROR")+strings.Count(reopenLog, "level=WARN"))
		})
	}
}

// reviewDiskState names what the dead process left: the snapshot's sequence,
// the journal's base and highest sequence and its frames by action, and a
// leftover checkpoint temp file.
func reviewDiskState(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "main.gob"))
	if err != nil {
		t.Fatal(err)
	}
	snap, err := decodeSnapshotBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	wal, err := os.ReadFile(journalPath(dir, "main"))
	if err != nil {
		t.Fatal(err)
	}
	h, frames, highest, validEnd, err := parseJournal(wal)
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]int{}
	for _, f := range frames {
		actions[f.Action]++
	}
	left := checkpointTempsLeft(t, dir, "main")
	return fmt.Sprintf("snapshot_seq=%d wal_base=%d wal_highest=%d wal_valid=%d/%d wal_frames=%v checkpoint_tmp_left=%v",
		snap.AppliedWALSequence, h.BaseSequence, highest, validEnd, len(wal), actions, len(left) != 0)
}

// checkpointTempsLeft lists database's checkpoint temps in dir: any
// <db>.<anything>.gob.checkpoint.tmp (the per-attempt name checkpointTempPath
// makes) and the old fixed <db>.gob.checkpoint.tmp. It fails if a name
// checkpointTempPath makes now would not be listed, so it follows the naming.
func checkpointTempsLeft(t *testing.T, dir, database string) []string {
	t.Helper()
	isTemp := func(name string) bool {
		return name == database+checkpointTempSuffix ||
			strings.HasPrefix(name, database+".") && strings.HasSuffix(name, checkpointTempSuffix)
	}
	if sample := filepath.Base(checkpointTempPath(dir, database, 7)); !isTemp(sample) {
		t.Fatalf("checkpointTempsLeft does not match the checkpoint temp name %q", sample)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		if isTemp(e.Name()) {
			left = append(left, e.Name())
		}
	}
	return left
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

// TestWalframesReviewKillChild is the child: it runs only with
// WFREVIEW_CHILD_DIR set, and never returns on its own once it reaches its
// kill point.
func TestWalframesReviewKillChild(t *testing.T) {
	dir := os.Getenv("WFREVIEW_CHILD_DIR")
	if dir == "" {
		t.Skip("parent process")
	}
	mode, expected := os.Getenv("WFREVIEW_CHILD_MODE"), os.Getenv("WFREVIEW_CHILD_EXPECTED")
	ctx := context.Background()
	store, err := Open(ctx, dir, "main", slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: engineTestServer(t).URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	// freeze runs with store.mu held: it writes the published engine's image,
	// says where it is, and keeps the lock until the parent kills it.
	freeze := func(label string) {
		engine := store.engines["main"]
		var buf bytes.Buffer
		if err := gob.NewEncoder(&buf).Encode(engine); err != nil {
			panic(err)
		}
		if err := os.WriteFile(expected, buf.Bytes(), 0o644); err != nil {
			panic(err)
		}
		fmt.Printf("WFREVIEW-AT %s seq=%d memories=%d\n", label, engine.AppliedWALSequence, len(engine.Memories))
		_ = os.Stdout.Sync()
		for {
			time.Sleep(time.Hour)
		}
	}
	ack := func(kind string) {
		if mode == "append:"+kind {
			store.mu.Lock()
			freeze(mode)
		}
	}
	a := engineTestSave(t, store, "a", "alpha", "alpha body")
	b := engineTestSave(t, store, "b", "beta", "beta body")
	c := engineTestSave(t, store, "c", "gamma", "gamma body")
	stateTestEmbed(t, store, "embed-a", a)
	ack("embed")
	published, _ := publishedNow(store, "main")
	if _, err := newIndexService(ctx, store).settleAuto("main", c, published.AutoEmbeds[c], "failed", "review_failure"); err != nil {
		t.Fatal(err)
	}
	ack("auto_embed")
	if err := engineTestIndexRun(ctx, store); err != nil {
		t.Fatal(err)
	}
	ack("index_run")
	strength := 0.5 // graph frames (gormlin_bugs:582): a bidirectional link, a link, an unlink
	for _, m := range []seam.PalaceGraphMutation{
		{CommandID: "link-ab", Database: "main", Action: "link", SourceID: a, TargetID: b, RelationType: "relates_to", Strength: &strength, Bidirectional: true},
		{CommandID: "link-ac", Database: "main", Action: "link", SourceID: a, TargetID: c, RelationType: "depends_on", Strength: &strength},
		{CommandID: "unlink-ab", Database: "main", Action: "unlink", SourceID: a, TargetID: b, RelationType: "relates_to", Bidirectional: true},
	} {
		if _, err := store.MutateGraph(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	ack("graph")
	stage := strings.TrimPrefix(mode, "checkpoint:")
	store.mu.Lock()
	store.ckpt.floor = 1 // the limit becomes a quarter of the snapshot: the next append schedules a checkpoint
	store.ckpt.hook = func(at, _ string) error {
		switch {
		case at == "encoded" && stage != "encoded":
			time.Sleep(300 * time.Millisecond) // writes land during the encode; the swap must carry them
		case at == stage && at == "renamed":
			freeze(mode) // the swap holds the lock here
		case at == stage:
			store.mu.Lock()
			freeze(mode)
		}
		return nil
	}
	store.mu.Unlock()
	for i := 0; ; i++ {
		id := engineTestSave(t, store, fmt.Sprintf("w-%d", i), fmt.Sprintf("written %d", i), "written while a checkpoint may run")
		stateTestEmbed(t, store, fmt.Sprintf("we-%d", i), id)
	}
}
