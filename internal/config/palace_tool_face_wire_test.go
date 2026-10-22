package config

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// ReadConfig is the public wire projection. Legacy null families must serialize
// as an empty array without changing the durable snapshot that other consumers read.
func TestReadConfigNormalizesLegacyPalaceToolFaceFamiliesOnlyOnWire(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	root := t.TempDir()
	db, err := ledger.Open(ctx, filepath.Join(root, "config.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seed := Defaults().WithDataRoot(root)
	a, err := OpenAuthority(ctx, db, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { a.Close() }()

	for _, tc := range []struct {
		name, storedFamilies, wireFamilies string
		wantSnapshotFamiliesNil            bool
	}{
		{name: "legacy null", storedFamilies: "null", wireFamilies: `[]`, wantSnapshotFamiliesNil: true},
		{name: "explicit empty", storedFamilies: `[]`, wireFamilies: `[]`},
		{name: "selected family", storedFamilies: `["palace_memory"]`, wireFamilies: `["palace_memory"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := storedRevisionJSON(ctx, t, db, 1)
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(before), &fields); err != nil {
				t.Fatal(err)
			}
			var faces []map[string]json.RawMessage
			if err := json.Unmarshal(fields["palace_tool_faces"], &faces); err != nil || len(faces) != 1 {
				t.Fatalf("stored faces: len=%d err=%v", len(faces), err)
			}
			faces[0]["families"] = json.RawMessage(tc.storedFamilies)
			fields["palace_tool_faces"], err = json.Marshal(faces)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			tx, err := db.BeginWrite(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, `UPDATE configuration_revisions SET snapshot_json=? WHERE revision=1`, string(raw)); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			storedBeforeRead := storedRevisionJSON(ctx, t, db, 1)
			a.Close()
			a, err = OpenAuthority(ctx, db, seed, nil)
			if err != nil {
				t.Fatal(err)
			}

			snapshot, err := a.Read(ctx)
			if err != nil || len(snapshot.Config.PalaceToolFaces) != 1 ||
				(snapshot.Config.PalaceToolFaces[0].Families == nil) != tc.wantSnapshotFamiliesNil {
				t.Fatalf("stored snapshot face=%+v err=%v", snapshot.Config.PalaceToolFaces, err)
			}
			view, err := a.ReadConfig(ctx)
			if err != nil {
				t.Fatal(err)
			}
			wire, err := json.Marshal(view)
			if err != nil {
				t.Fatal(err)
			}
			var decoded struct {
				Faces []struct {
					Families json.RawMessage `json:"families"`
				} `json:"palace_tool_faces"`
			}
			if err := json.Unmarshal(wire, &decoded); err != nil || len(decoded.Faces) != 1 {
				t.Fatalf("wire faces: %s err=%v", wire, err)
			}
			if got := string(decoded.Faces[0].Families); got != tc.wireFamilies {
				t.Fatalf("wire families=%s, want %s", got, tc.wireFamilies)
			}
			if after := storedRevisionJSON(ctx, t, db, 1); after != storedBeforeRead {
				t.Fatal("ReadConfig changed the durable snapshot")
			}
		})
	}
}
