package runartifacts

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRunReviewCatalogPreservesAcceptedParentSelection(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "catalog.db"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ref := seam.RunReviewSetRef{RunID: "run", SnapshotID: "snapshot", SourceSetID: "set", CatalogRevision: 5, Digest: strings.Repeat("b", 64)}
	endpoint := seam.SurfaceEndpoint{PrincipalID: "principal"}
	repo := filepath.Join(t.TempDir(), "repo")
	location := canonicalLocationID(repo, "workspace", "src/shared.txt")
	file := seam.RunArtifactFile{ArtifactID: "file", Group: seam.RunArtifactUncommitted, Repository: repo,
		LocationID: location, Path: "src/shared.txt", Sources: []seam.RunArtifactSourceRef{{SourceKind: "review_proposal", SourceID: "proposal", Revision: 1}}}
	fileRaw, _ := json.Marshal(file)
	proposalRaw, _ := json.Marshal(map[string]any{"snapshot": map[string]any{"repository": repo,
		"files": []any{map[string]any{"path": file.Path, "after": map[string]any{"sha256": strings.Repeat("a", 64)}}}}})
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	statements := []string{
		`CREATE TABLE dag_runs(run_id TEXT PRIMARY KEY,parent_conversation_id TEXT,parent_standing_agent_id TEXT,parent_head_id TEXT,parent_generation INTEGER,parent_binding_json TEXT)`,
		`CREATE TABLE review_proposals(proposal_id TEXT PRIMARY KEY,principal_id TEXT,run_id TEXT,snapshot_json TEXT)`,
	}
	statements = append(statements, Migration().SQL...)
	for _, statement := range statements {
		if _, err = tx.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	for _, insert := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO dag_runs VALUES('run','parent','agent:prime:main','accepted-head',0,'{}')`, nil},
		{`INSERT INTO review_proposals VALUES('proposal','principal','run',?)`, []any{string(proposalRaw)}},
		{`INSERT INTO run_artifact_catalog_snapshots(snapshot_id,principal_id,run_id,catalog_revision,observed_at,state,uncommitted_count,source_set_id,source_set_digest,source_set_state,issues_json) VALUES('snapshot','principal','run',5,'2026-10-18T17:34:15Z','available',1,'set',?,'available','[]')`, []any{ref.Digest}},
		{`INSERT INTO run_artifact_catalog_files VALUES('snapshot',1,'file',?)`, []any{string(fileRaw)}},
	} {
		if _, err = tx.Exec(ctx, insert.sql, insert.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	store := &Store{ledger: db}
	for _, test := range []struct {
		name, raw string
		route     bool
	}{
		{"accepted_route_envelope", `{"binding":{"model_binding_id":""},"route_model":{"account_id":"account","route_instance_id":"route","route_type_id":"RT-ANTHROPIC-SUBSCRIPTION-MESSAGES","vendor_model_id":"claude-sonnet-5-5","execution_mode":"ordinary","configuration_revision":58}}`, true},
		{"accepted_binding_envelope", `{"binding":{"model_binding_id":"binding","account_id":"account","vendor_model_id":"model"}}`, false},
		{"historical_bare_binding", `{"model_binding_id":"binding","account_id":"account","vendor_model_id":"model"}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			write, err := db.BeginWrite(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer write.Rollback()
			if _, err = write.Exec(ctx, `UPDATE dag_runs SET parent_binding_json=? WHERE run_id='run'`, test.raw); err != nil {
				t.Fatal(err)
			}
			if err = write.Commit(); err != nil {
				t.Fatal(err)
			}
			source, err := store.ResolveRunReviewSet(ctx, endpoint, ref)
			if err != nil {
				t.Fatal(err)
			}
			if source.Reference != ref || source.Parent.HeadID != "accepted-head" || len(source.Repositories) != 1 || len(source.Repositories[0].Files) != 1 {
				t.Fatalf("complete source membership/parent changed: %+v", source)
			}
			if test.route {
				if source.Binding.ModelBindingID != "" || source.RouteModel == nil || source.RouteModel.AccountID != "account" || source.RouteModel.VendorModelID != "claude-sonnet-5-5" || source.RouteModel.ConfigurationRevision != 58 {
					t.Fatalf("actual accepted route was discarded or replaced: %+v", source)
				}
			} else if source.RouteModel != nil || source.Binding.ModelBindingID != "binding" || source.Binding.AccountID != "account" {
				t.Fatalf("historical binding selection changed: %+v", source)
			}
			writer, err := db.BeginWrite(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Rollback()
			revalidated, err := store.ValidateRunReviewSetTx(ctx, writer, endpoint, ref)
			if err != nil || !reflect.DeepEqual(source, revalidated) {
				t.Fatalf("final writer resolved a different accepted selection: %+v %v", revalidated, err)
			}
		})
	}
}
