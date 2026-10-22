package config

// palace_tool_faces_store_test.go — the persisted round trip of the face list
// through a real ledger, the way durable_test.go drives the authority. It proves
// the three things a unit test cannot: an applied list edit is durable and bumps
// the revision; a refused edit leaves the revision alone with its cause on the
// receipt; and a stored pre-list revision reads as one list entry, after which the
// next save writes the list and never the legacy key.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPalaceToolFacesPersistThroughTheLedger(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	root := t.TempDir()
	l, err := ledger.Open(ctx, filepath.Join(root, "config.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seed := Defaults().WithDataRoot(root)
	a, err := OpenAuthority(ctx, l, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	// 1. An applied whole-list edit: revision 1 -> 2, and the list is what is stored.
	faces := twoFaces()
	r, err := a.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: "faces-one", ExpectedRevision: 1,
		Source: "test", Patch: seam.ConfigPatch{PalaceToolFaces: &faces}})
	if err != nil || r.Outcome != "applied" || r.ResultingRevision == nil || *r.ResultingRevision != 2 {
		t.Fatalf("apply: %+v %v", r, err)
	}
	snap, err := a.Read(ctx)
	if err != nil || snap.Revision != 2 || len(snap.Config.PalaceToolFaces) != 2 || snap.Config.PalaceToolFaces[0].ID != "codex" {
		t.Fatalf("stored list after apply: rev=%d faces=%+v %v", snap.Revision, snap.Config.PalaceToolFaces, err)
	}

	// 2. A refused edit: the revision stays at 2 and the receipt names the clash.
	clash := twoFaces()
	clash[1].Listen = "127.0.0.1:52219"
	r, err = a.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: "faces-clash", ExpectedRevision: 2,
		Source: "test", Patch: seam.ConfigPatch{PalaceToolFaces: &clash}})
	if err != nil || r.Outcome != "rejected" || !strings.Contains(r.Message, "both listen on 127.0.0.1:52219") {
		t.Fatalf("clashing list was not refused by name: %+v %v", r, err)
	}
	if snap, _ = a.Read(ctx); snap.Revision != 2 {
		t.Fatalf("a refused edit moved the revision to %d", snap.Revision)
	}

	// 3. The retired single-face patch is refused by name, with no revision.
	legacy := legacyFace()
	r, err = a.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: "faces-legacy", ExpectedRevision: 2,
		Source: "test", Patch: seam.ConfigPatch{PalaceToolFace: &legacy}})
	if err != nil || r.Outcome != "rejected" || !strings.Contains(r.Message, "palace_tool_faces") {
		t.Fatalf("legacy single-face patch was not refused by name: %+v %v", r, err)
	}

	// 4. Rewrite revision 2 to the pre-list shape a running install holds today, then
	// reopen: it reads as ONE list entry with its listen address kept.
	storedLegacyRevision(ctx, t, l, 2, legacy)
	reopened, err := OpenAuthority(ctx, l, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	snap, err = reopened.Read(ctx)
	if err != nil || len(snap.Config.PalaceToolFaces) != 1 || snap.Config.PalaceToolFaces[0].ID != "gormlin-current-palace" ||
		snap.Config.PalaceToolFaces[0].Listen != "127.0.0.1:52219" {
		t.Fatalf("stored legacy revision did not read as one list entry: %+v %v", snap.Config.PalaceToolFaces, err)
	}

	// 5. The next save writes the LIST, and the stored row carries no legacy key.
	next := twoFaces()
	r, err = reopened.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: "faces-after-legacy", ExpectedRevision: 2,
		Source: "test", Patch: seam.ConfigPatch{PalaceToolFaces: &next}})
	if err != nil || r.Outcome != "applied" || r.ResultingRevision == nil || *r.ResultingRevision != 3 {
		t.Fatalf("save after the legacy revision: %+v %v", r, err)
	}
	raw := storedRevisionJSON(ctx, t, l, 3)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	if _, hasList := fields["palace_tool_faces"]; !hasList {
		t.Fatal("the save did not write the palace_tool_faces list")
	}
	if _, hasLegacy := fields["PalaceToolFace"]; hasLegacy {
		t.Fatal("the save wrote the retired PalaceToolFace key again")
	}
}

// storedRevisionJSON reads one stored revision's snapshot JSON.
func storedRevisionJSON(ctx context.Context, t *testing.T, l *ledger.Ledger, revision uint64) string {
	t.Helper()
	tx, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var raw string
	if err := tx.QueryRow(ctx, `SELECT snapshot_json FROM configuration_revisions WHERE revision=?`, revision).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

// storedLegacyRevision rewrites one stored revision so it holds the retired single
// object and no list, the shape a revision written before this change has.
func storedLegacyRevision(ctx context.Context, t *testing.T, l *ledger.Ledger, revision uint64, face seam.FaceConfig) {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(storedRevisionJSON(ctx, t, l, revision)), &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "palace_tool_faces")
	legacy, err := json.Marshal(face)
	if err != nil {
		t.Fatal(err)
	}
	fields["PalaceToolFace"] = legacy
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ctx, `UPDATE configuration_revisions SET snapshot_json=? WHERE revision=?`, string(raw), revision); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
