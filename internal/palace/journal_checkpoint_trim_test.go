//go:build !palacescale

package palace

// journal_checkpoint_trim_test.go - an off-lock checkpoint drops old embedding
// receipts (journal_checkpoint_trim.go): the snapshot holds the kept ones, the
// engine it publishes is exactly what that snapshot plus the carried frames
// replay to, an embed made during the encode keeps its receipt, the pinned
// cohort answers the same, and a failed checkpoint leaves what it always did.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// trimTestStore is a store holding n memories, each embedded once, with every
// size-triggered checkpoint held off until the test lowers the floor.
func trimTestStore(t *testing.T, n int) (*Store, string, *syncBuffer, []int64) {
	t.Helper()
	store, dir, logs := stateTestStore(t)
	setCheckpointFloor(store, 1<<40)
	ids := make([]int64, 0, n)
	for i := 0; i < n; i++ {
		id := engineTestSave(t, store, fmt.Sprintf("save-%d", i), fmt.Sprintf("memory %d", i), fmt.Sprintf("body of memory %d", i))
		stateTestEmbed(t, store, fmt.Sprintf("embed-%d", i), id)
		ids = append(ids, id)
	}
	return store, dir, logs, ids
}

func setCheckpointFloor(store *Store, floor int64) {
	store.mu.Lock()
	store.ckpt.floor = floor
	store.mu.Unlock()
}

// holdNextCheckpoint makes the next append start a size-triggered checkpoint
// and holds it after its encode: held closes then, and it goes on when release
// is closed.
func holdNextCheckpoint(store *Store) (held, release chan struct{}) {
	held, release = make(chan struct{}), make(chan struct{})
	var once atomic.Bool
	store.mu.Lock()
	store.ckpt.floor = 1
	store.ckpt.hook = func(at, _ string) error {
		if at == "encoded" && once.CompareAndSwap(false, true) {
			close(held)
			<-release
		}
		return nil
	}
	store.mu.Unlock()
	return held, release
}

// trimTestPins is PinnedCohortFromStore's answer for the configured model,
// its alias and an absent model.
func trimTestPins(store *Store) string {
	var b strings.Builder
	for _, model := range []string{"test-embed", "test-embed:latest", "absent-model"} {
		cohort, source := PinnedCohortFromStore(store, model)
		fmt.Fprintf(&b, "%s=%+v/%s ", model, cohort, source)
	}
	return b.String()
}

func diskSnapshot(t *testing.T, dir string) *snapshotData {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "main.gob"))
	if err != nil {
		t.Fatal(err)
	}
	snap, err := decodeSnapshotBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func receiptKeyOf(t *testing.T, engine *snapshotData, command string) string {
	t.Helper()
	for key, receipt := range engine.EmbeddingReceipts {
		if receipt.CommandID == command {
			return key
		}
	}
	t.Fatalf("no receipt for %s", command)
	return ""
}

// withoutReceipts is an image of engine with its receipts left out.
func withoutReceipts(t *testing.T, engine *snapshotData) *snapshotData {
	image := engineImage(t, engine)
	image.EmbeddingReceipts = nil
	return image
}

var trimmedLine = regexp.MustCompile(`msg="palace checkpoint trimmed embedding receipts" module=palace operation=checkpoint ` +
	`database=main trigger=(\w+) sequence=\d+ receipts_kept=(\d+) receipts_dropped=(\d+) receipts_with_carried_frames=(\d+)`)

// TestCheckpointTrimKeepsEmbedsMadeDuringItsEncode: 110 receipts, a wal_size
// checkpoint held after its encode while embeds (one reusing a dropped key)
// and a save land, then Close and a reopen. Every engine published equals what
// its files replay to, and the pinned cohort answers the same throughout.
func TestCheckpointTrimKeepsEmbedsMadeDuringItsEncode(t *testing.T) {
	store, dir, logs, ids := trimTestStore(t, 90)
	for i := 0; i < 20; i++ {
		stateTestEmbed(t, store, fmt.Sprintf("again-%d", i), ids[i])
	}
	full, _ := publishedNow(store, "main")
	pins, oldKey := trimTestPins(store), receiptKeyOf(t, full, "embed-0")
	held, release := holdNextCheckpoint(store)
	stateTestEmbed(t, store, "trigger", ids[1])
	<-held
	setCheckpointFloor(store, 1<<40)
	during := []string{"embed-0"} // its key is among the oldest, so the trim drops it from the snapshot
	stateTestEmbed(t, store, "embed-0", ids[0])
	for i := 0; i < 5; i++ {
		during = append(during, fmt.Sprintf("during-%d", i))
		stateTestEmbed(t, store, during[len(during)-1], ids[40+i])
	}
	late := engineTestSave(t, store, "late", "late", "saved while the checkpoint encodes")
	stateTestEmbed(t, store, "during-late", late)
	during = append(during, "during-late")
	before, _ := publishedNow(store, "main")
	close(release)
	store.ckpt.wg.Wait()

	match := trimmedLine.FindStringSubmatch(logs.String())
	if match == nil || match[1] != "wal_size" || strings.Count(logs.String(), "palace checkpoint trimmed embedding receipts") != 1 {
		t.Fatalf("want one trim INFO for the wal_size checkpoint:\n%s", logs.String())
	}
	kept, _ := strconv.Atoi(match[2])
	dropped, _ := strconv.Atoi(match[3])
	withCarried, _ := strconv.Atoi(match[4])
	if dropped == 0 || kept+dropped != len(full.EmbeddingReceipts)+1 || kept > receiptDebugTail+1 {
		t.Fatalf("kept=%d dropped=%d of %d receipts captured", kept, dropped, len(full.EmbeddingReceipts)+1)
	}
	disk := diskSnapshot(t, dir)
	if _, ok := disk.EmbeddingReceipts[oldKey]; len(disk.EmbeddingReceipts) != kept || ok {
		t.Fatalf("the snapshot holds %d receipts (want %d), dropped key present=%v", len(disk.EmbeddingReceipts), kept, ok)
	}
	after, _ := publishedNow(store, "main")
	if len(after.EmbeddingReceipts) != withCarried {
		t.Fatalf("published engine holds %d receipts, the INFO said %d", len(after.EmbeddingReceipts), withCarried)
	}
	for _, command := range during {
		key := receiptKeyOf(t, before, command)
		if got, ok := after.EmbeddingReceipts[key]; !ok || !reflect.DeepEqual(got, before.EmbeddingReceipts[key]) {
			t.Fatalf("the receipt of %s, embedded during the encode, was not kept (present=%v)", command, ok)
		}
	}
	if after.EmbeddingReceipts[oldKey].SavedAt == full.EmbeddingReceipts[oldKey].SavedAt {
		t.Fatal("the re-embedded key kept its old receipt")
	}
	for key, receipt := range after.EmbeddingReceipts {
		if !reflect.DeepEqual(before.EmbeddingReceipts[key], receipt) {
			t.Fatalf("receipt %s is not the one the engine held before the swap", key)
		}
	}
	if field := firstEngineDifference(withoutReceipts(t, after), withoutReceipts(t, before)); field != "" {
		t.Fatalf("the swap changed more than the receipts: %s differs", field)
	}
	if got, _ := reopenImage(t, crashCopy(t, dir)); !reflect.DeepEqual(got, engineImage(t, after)) {
		t.Fatalf("the published engine is not what its snapshot and journal replay to: %s differs", firstEngineDifference(got, engineImage(t, after)))
	}
	if got := trimTestPins(store); got != pins {
		t.Fatalf("pinned cohort changed:\nbefore %s\nafter  %s", pins, got)
	}
	stateTestEmbed(t, store, "after-swap", ids[60]) // a commit on the trimmed engine (both verify hooks run)

	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	closed, _ := publishedNow(store, "main")
	if actions := walActions(t, journalPath(dir, "main")); len(actions) != 0 {
		t.Fatalf("Close left frames %v", actions)
	}
	reopened, err := Open(context.Background(), dir, "main", slog.New(slog.NewTextHandler(&syncBuffer{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reopened.mu.Lock()
	engine, err := reopened.loadEngineLocked("main")
	reopened.mu.Unlock()
	if err != nil || !reflect.DeepEqual(engineImage(t, engine), engineImage(t, closed)) {
		t.Fatalf("after Close the files reopen to a different engine (%v)", err)
	}
	if got := trimTestPins(reopened); got != pins {
		t.Fatalf("pinned cohort changed across Close and reopen:\nbefore %s\nafter  %s", pins, got)
	}
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "trimmed embedding receipts") || strings.Contains(line, `msg="palace checkpoint" `) {
			t.Logf("log: %s", line)
		}
	}
}

// TestCheckpointTrimFailureLeavesWhatItAlwaysDid: a checkpoint that would trim
// fails after its encode (the old pair stays, untrimmed) or after its rename
// (the trimmed snapshot and the old journal); either way it is one ERROR with
// the real error, no trim INFO, and the store answers what the files reopen to.
func TestCheckpointTrimFailureLeavesWhatItAlwaysDid(t *testing.T) {
	for _, stage := range []string{"encoded", "renamed"} {
		t.Run(stage, func(t *testing.T) {
			store, dir, logs, _ := trimTestStore(t, 70)
			published, _ := publishedNow(store, "main")
			want := engineImage(t, published)
			store.mu.Lock()
			store.ckpt.hook = func(at, _ string) error {
				if at == stage {
					return errors.New("injected failure at " + at)
				}
				return nil
			}
			store.mu.Unlock()
			if err := store.checkpointOffLock("main", "test"); err == nil {
				t.Fatal("the injected failure was not returned")
			}
			if !strings.Contains(logs.String(), "error=\"injected failure at "+stage+"\"") || strings.Contains(logs.String(), "trimmed embedding receipts") {
				t.Fatalf("want the ERROR with the real error and no trim INFO:\n%s", logs.String())
			}
			got, _ := reopenImage(t, crashCopy(t, dir))
			switch stage {
			case "encoded":
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("files after a failed encode reopen differently: %s differs", firstEngineDifference(got, want))
				}
			case "renamed":
				if len(got.EmbeddingReceipts) >= len(want.EmbeddingReceipts) || firstEngineDifference(withoutReceipts(t, got), withoutReceipts(t, want)) != "" {
					t.Fatalf("the renamed snapshot should hold only fewer receipts: %d of %d", len(got.EmbeddingReceipts), len(want.EmbeddingReceipts))
				}
			}
			store.mu.Lock()
			store.ckpt.hook = nil
			engine, err := store.loadEngineLocked("main")
			store.mu.Unlock()
			if err != nil || !reflect.DeepEqual(engineImage(t, engine), got) {
				t.Fatalf("the store answers differently from its files after the failure (%v)", err)
			}
		})
	}
}
