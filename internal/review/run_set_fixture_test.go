package review

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type runSetFixture struct {
	t    *testing.T
	root string
}

func newRunSetFixture(t *testing.T) runSetFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	f := runSetFixture{t: t, root: t.TempDir()}
	f.git("init", "--quiet")
	f.git("config", "user.name", "Fixture Agent")
	f.git("config", "user.email", "jeff+sandy@spectrumgamecreations.com")
	f.git("config", "core.autocrlf", "false")
	f.git("config", "core.filemode", "false")
	f.write("same.txt", "before\n")
	f.write("other.txt", "unrelated before\n")
	f.write("stable.txt", "retained unchanged member\n")
	f.git("add", "--", "same.txt", "other.txt", "stable.txt")
	f.git("-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "Isolated run-review fixture\n\nCo-Authored-By: Fixture Agent <fixture@example.invalid>")
	return f
}

func (f runSetFixture) git(args ...string) string {
	f.t.Helper()
	value, err := gitText(context.Background(), f.root, args...)
	if err != nil {
		f.t.Fatal(err)
	}
	return value
}

func (f runSetFixture) write(path, value string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.root, path), []byte(value), 0600); err != nil {
		f.t.Fatal(err)
	}
}

func runSetSource(repositories ...seam.RunReviewRepositorySource) seam.RunReviewSetSource {
	return seam.RunReviewSetSource{Reference: seam.RunReviewSetRef{RunID: "run", SnapshotID: "catalog-snapshot", SourceSetID: "whole-set", CatalogRevision: 4, Digest: digest([]byte("immutable membership"))},
		PrincipalID: "principal", Parent: seam.ConversationCoordinate{StandingAgentID: "prime", ConversationID: "parent", HeadID: "head", Generation: 1},
		Binding: seam.WorkBindingIntent{ModelBindingID: "binding"}, Repositories: repositories}
}

func runSetFileSource(id seam.OpaqueID) seam.RunReviewFileSource {
	return seam.RunReviewFileSource{ArtifactID: id, Path: "same.txt", Sources: []seam.RunReviewSourceReference{{RunArtifactSourceRef: seam.RunArtifactSourceRef{SourceID: id, SourceKind: "worker_proposal", Revision: 1}, Digest: digest([]byte(string(id)))}}}
}

type runCatalogFixture struct {
	source                      seam.RunReviewSetSource
	resolveCalls, validateCalls int
}

func (f *runCatalogFixture) ResolveRunReviewSet(context.Context, seam.SurfaceEndpoint, seam.RunReviewSetRef) (seam.RunReviewSetSource, error) {
	f.resolveCalls++
	return f.source, nil
}
func (f *runCatalogFixture) ValidateRunReviewSetTx(context.Context, *ledger.WriteTx, seam.SurfaceEndpoint, seam.RunReviewSetRef) (seam.RunReviewSetSource, error) {
	f.validateCalls++
	return f.source, nil
}

type runEndpointFixture struct{ principal seam.OpaqueID }

func (f runEndpointFixture) ValidateEndpointReadTx(_ context.Context, _ *ledger.ReadTx, endpoint seam.SurfaceEndpoint) error {
	return f.check(endpoint)
}
func (f runEndpointFixture) ValidateEndpointTx(_ context.Context, _ *ledger.WriteTx, endpoint seam.SurfaceEndpoint) error {
	return f.check(endpoint)
}
func (f runEndpointFixture) check(endpoint seam.SurfaceEndpoint) error {
	if endpoint.PrincipalID != f.principal {
		return os.ErrPermission
	}
	return nil
}

func runSetLedger(t *testing.T) *ledger.Ledger {
	t.Helper()
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "review.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, migration := range []ledger.Migration{Migration(), ActionsMigration(), RevertStateMigration(), RunSetMigration()} {
		tx, err := db.BeginWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(ctx, statement); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	return db
}
