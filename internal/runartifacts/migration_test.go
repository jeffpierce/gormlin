package runartifacts

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestMigrationUsesSQLiteSafeFileExistsColumn(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "run-artifacts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, statement := range Migration().SQL {
		if _, err = tx.Exec(statement); err != nil {
			t.Fatalf("migration statement failed: %v\n%s", err, statement)
		}
	}
	if _, err = tx.Exec(`INSERT INTO run_artifact_publications(publication_id,principal_id,run_id,operation_id,tool_call_id,request_digest,intent,created_at) VALUES('pub','principal','run','op','call','digest','explicit','now')`); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`INSERT INTO run_artifact_file_versions(version_id,publication_id,ordinal,location_id,location_intent,repository,path,mode,file_exists,object_digest,object_media_type,object_size,created_at) VALUES('version','pub',1,'location','workspace','repo','file.txt','100644',1,'digest','text/plain',1,'now')`); err != nil {
		t.Fatal(err)
	}
	var exists int
	if err = tx.QueryRow(`SELECT file_exists FROM run_artifact_file_versions WHERE version_id='version'`).Scan(&exists); err != nil || exists != 1 {
		t.Fatalf("file existence fact did not round-trip: %d %v", exists, err)
	}
}
