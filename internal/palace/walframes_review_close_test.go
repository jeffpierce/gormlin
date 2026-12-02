//go:build !palacescale

package palace

// walframes_review_close_test.go — walframes review: what Close leaves for the
// wave 2 build (61309bc1d), and the file pair no crash can leave. With
// GORMLIN_WFREVIEW_FIXTURE=<empty dir> the tests also copy their palaces
// there (closed/<case>, crashed/<case>) for the wave 2 witness to open.

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func reviewFixture(t *testing.T, kind, name, dir string) {
	root := os.Getenv("GORMLIN_WFREVIEW_FIXTURE")
	if root == "" {
		return
	}
	copyDirFiles(t, dir, filepath.Join(root, kind, name))
	// manifest-<db>.txt: what this build replays from the files, in the
	// format the wave 2 witness prints.
	snaps, _ := filepath.Glob(filepath.Join(dir, "*.gob"))
	for _, snap := range snaps {
		db := strings.TrimSuffix(filepath.Base(snap), ".gob")
		if strings.HasPrefix(db, "_") {
			continue
		}
		raw, err := os.ReadFile(snap)
		wal, walErr := os.ReadFile(journalPath(dir, db))
		if err == nil && walErr == nil {
			var engine *snapshotData
			if engine, _, err = replayJournalArtifacts(raw, wal, db); err == nil {
				err = os.WriteFile(filepath.Join(root, kind, name+".manifest-"+db+".txt"), []byte(fixtureManifest(engine)), 0o644)
			}
		}
		if err != nil || walErr != nil {
			t.Fatalf("fixture manifest %s/%s %s: %v %v", kind, name, db, err, walErr)
		}
	}
}

func reviewEmbedIn(t *testing.T, store *Store, database, command string, id int64) {
	t.Helper()
	if _, err := store.EmbedMemory(context.Background(), seam.PalaceEmbedRequest{CommandID: command, Database: database, MemoryID: id}); err != nil {
		t.Fatalf("embed %s: %v", command, err)
	}
}

func reviewSaveIn(t *testing.T, store *Store, database, command string) int64 {
	t.Helper()
	r, err := store.MutateMemory(context.Background(), seam.PalaceMemoryMutation{CommandID: command, Database: database, Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: command, Content: command + " body"}})
	if err != nil {
		t.Fatalf("save %s: %v", command, err)
	}
	return r.Memory.ID
}

// TestWalframesReviewCloseFoldsUnopenedAndDroppedDatabases: a crash leaves
// state frames in two databases. The next session never touches "other" and
// tears an embed frame in "main" (its engine is dropped). Close must still
// leave both journals with no state frame.
func TestWalframesReviewCloseFoldsUnopenedAndDroppedDatabases(t *testing.T) {
	ctx := context.Background()
	store, dir, _ := stateTestStore(t)
	if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-other", Name: "other"}); err != nil {
		t.Fatal(err)
	}
	for _, db := range []string{"main", "other"} {
		for i := 0; i < 3; i++ {
			reviewEmbedIn(t, store, db, db+"-embed-"+string(rune('a'+i)), reviewSaveIn(t, store, db, db+"-save-"+string(rune('a'+i))))
		}
	}
	crashed := crashCopy(t, dir)
	reviewFixture(t, "crashed", "two-db", crashed)
	var logs syncBuffer
	next, err := Open(ctx, crashed, "main", slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	next.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: engineTestServer(t).URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	next.mu.Lock()
	next.ckpt.appendFault = func(_, action string, appended []byte) []byte {
		if action == frameKindEmbed {
			return appended[:len(appended)/3]
		}
		return nil
	}
	next.mu.Unlock()
	torn := reviewSaveIn(t, next, "main", "main-torn")
	if _, err := next.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: "torn", Database: "main", MemoryID: torn}); err == nil {
		t.Fatal("a torn embed frame succeeded")
	}
	if err := next.Close(); err != nil {
		t.Fatalf("Close: %v\n%s", err, logs.String())
	}
	for _, db := range []string{"main", "other"} {
		actions := walActions(t, journalPath(crashed, db))
		if actions[frameKindEmbed]+actions[frameKindAutoEmbed]+actions[frameKindIndexRun] != 0 {
			t.Fatalf("Close left state frames in %s: %v", db, actions)
		}
		if !strings.Contains(logs.String(), "database="+db+" trigger=close") {
			t.Fatalf("no close checkpoint INFO for %s:\n%s", db, logs.String())
		}
	}
	t.Logf("close INFO lines: %d; ERROR lines: %d", strings.Count(logs.String(), "trigger=close"), strings.Count(logs.String(), "level=ERROR"))
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "level=ERROR") || strings.Contains(line, "trigger=close") {
			t.Logf("log: %s", tail(line, 700))
		}
	}
	reviewFixture(t, "closed", "two-db", crashed)
}

// TestWalframesReviewOneKindCrashFixtures writes, for the wave 2 witness only,
// a crashed palace per state frame kind: saves, then exactly one frame of it.
func TestWalframesReviewOneKindCrashFixtures(t *testing.T) {
	if os.Getenv("GORMLIN_WFREVIEW_FIXTURE") == "" {
		t.Skip("fixture writer only")
	}
	ctx := context.Background()
	for _, kind := range []string{frameKindEmbed, frameKindAutoEmbed, frameKindIndexRun} {
		store, dir, _ := stateTestStore(t)
		a := engineTestSave(t, store, "a", "alpha", "alpha body")
		b := engineTestSave(t, store, "b", "beta", "beta body")
		switch kind {
		case frameKindEmbed:
			stateTestEmbed(t, store, "embed-a", a)
		case frameKindAutoEmbed:
			published, _ := publishedNow(store, "main")
			if _, err := newIndexService(ctx, store).settleAuto("main", b, published.AutoEmbeds[b], "failed", "review_failure"); err != nil {
				t.Fatal(err)
			}
		case frameKindIndexRun:
			owner := newIndexService(ctx, store)
			if _, err := owner.StartIndex(ctx, seam.PalaceIndexStart{CommandID: "review-index", Database: "main", Archive: "all", Mode: "all"}); err != nil {
				t.Fatal(err)
			}
			_ = owner.Close()
		}
		t.Logf("%s: crashed journal %v", kind, walActions(t, journalPath(dir, "main")))
		reviewFixture(t, "crashed", "one-"+kind, crashCopy(t, dir))
	}
}

// TestWalframesReviewCloseCarriesWritesMadeDuringItsEncode: a save that lands
// while the Close checkpoint encodes is carried as a save frame (old builds
// replay it); an embed that lands then is a whole checkpoint (after_close)
// and the Close checkpoint is abandoned. Either way no state frame is left.
func TestWalframesReviewCloseCarriesWritesMadeDuringItsEncode(t *testing.T) {
	for _, name := range []string{"save-during-close", "embed-during-close"} {
		t.Run(name, func(t *testing.T) {
			store, dir, logs := stateTestStore(t)
			a := engineTestSave(t, store, "a", "alpha", "alpha body")
			stateTestEmbed(t, store, "embed-a", a)
			fired := false
			store.mu.Lock()
			store.ckpt.hook = func(at, _ string) error {
				if at != "encoded" || fired {
					return nil
				}
				fired = true
				late := engineTestSave(t, store, "late", "late", "saved while Close encodes")
				if name == "embed-during-close" {
					stateTestEmbed(t, store, "late-embed", late)
				}
				return nil
			}
			store.mu.Unlock()
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			actions := walActions(t, journalPath(dir, "main"))
			if actions[frameKindEmbed]+actions[frameKindAutoEmbed]+actions[frameKindIndexRun] != 0 || !fired {
				t.Fatalf("after Close the journal holds %v (hook fired %v)", actions, fired)
			}
			text := logs.String()
			t.Logf("%s: journal after Close %v; close committed=%d abandoned=%d after_close=%d",
				name, actions, strings.Count(text, `msg="palace checkpoint" module=palace operation=checkpoint database=main trigger=close`),
				strings.Count(text, `msg="palace checkpoint abandoned"`), strings.Count(text, "trigger=after_close"))
			reviewFixture(t, "closed", name, dir)
		})
	}
}

// TestWalframesReviewSwappedOrderRefuses builds the one pair the checkpoint
// order never leaves (the old snapshot with the rebased journal) and wants a
// typed refusal at reopen, not a silent partial engine, with the files kept.
func TestWalframesReviewSwappedOrderRefuses(t *testing.T) {
	store, dir, _ := stateTestStore(t)
	a := engineTestSave(t, store, "a", "alpha", "alpha body")
	stateTestEmbed(t, store, "embed-a", a)
	before := crashCopy(t, dir)
	if err := store.checkpointOffLock("main", "test"); err != nil {
		t.Fatal(err)
	}
	engineTestSave(t, store, "b", "beta", "beta body") // a frame on the rebased journal
	after := crashCopy(t, dir)
	mixed := crashCopy(t, after)
	raw, err := os.ReadFile(filepath.Join(before, "main.gob"))
	if err == nil {
		err = os.WriteFile(filepath.Join(mixed, "main.gob"), raw, 0o644)
	}
	if err != nil {
		t.Fatal(err)
	}
	stateBefore := reviewDiskState(t, mixed)
	reopened, err := Open(context.Background(), mixed, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	reopened.mu.Lock()
	_, loadErr := reopened.loadEngineLocked("main")
	reopened.mu.Unlock()
	_ = reopened.Close()
	if loadErr == nil || errors.Is(loadErr, os.ErrNotExist) {
		t.Fatalf("an old snapshot under a rebased journal loaded (%v)", loadErr)
	}
	if got := reviewDiskState(t, mixed); got != stateBefore {
		t.Fatalf("the refused files changed: %s -> %s", stateBefore, got)
	}
	t.Logf("old snapshot + rebased journal (%s): refused with %q, files unchanged", stateBefore, loadErr)
	for _, size := range []int64{0, 1 << 20, 64 << 20, 243_800_000, 2 << 30} {
		t.Logf("checkpoint limit at snapshot %d bytes: %d bytes", size, checkpointWALLimit(size, 0))
	}
}
