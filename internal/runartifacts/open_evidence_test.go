package runartifacts

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	_ "modernc.org/sqlite"
)

type databaseQueryRow struct{ db *sql.DB }

func (q databaseQueryRow) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return q.db.QueryRowContext(ctx, query, args...)
}

func TestEvidenceOpenUsesExactVersionSourceAcrossLogicalFileIdentity(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "open.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range Migration().SQL {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.Exec(`INSERT INTO run_artifact_catalog_snapshots(snapshot_id,principal_id,run_id,catalog_revision,observed_at,state,issues_json) VALUES('snapshot','principal','run',1,'now','complete','[]')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO run_artifact_evidence_exports(export_id,principal_id,run_id,resource_kind,resource_id,attempt_id,artifact_id,source_id,path,object_digest,object_media_type,object_size,coverage_json,exit_observed,created_at) VALUES('export','principal','run','transcript','conversation','attempt','physical-export-id','exact-source-id','/exports/transcript.json','exact-digest','application/json',17,'{}',0,'now')`)
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{}
	ref, err := store.sourceObject(context.Background(), databaseQueryRow{db}, "run", "snapshot", &seam.RunArtifactAction{Kind: "open", SourceID: "exact-source-id", VersionID: "exact-source-id"})
	if err != nil {
		t.Fatal(err)
	}
	if ref != (objects.Ref{Digest: "exact-digest", MediaType: "application/json", Size: 17}) {
		t.Fatalf("resolved wrong retained source: %+v", ref)
	}
}
