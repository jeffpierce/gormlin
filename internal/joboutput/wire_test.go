package joboutput

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	_ "github.com/jeffpierce/gormlin/internal/browser/ownership"
	_ "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEmptyOutputWireUsesArrays(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	l, err := ledger.Open(ctx, filepath.Join(root, "ledger.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	owner := seam.HostProcessIdentity{MachineID: "wire-machine", PID: 1, CreationToken: "wire-owner"}
	repo := jobs.NewStore(l, log)
	admission, err := repo.Admit(ctx, seam.JobStartIntent{
		Producer:      seam.JobProducer{PrincipalID: "wire-principal", HostID: "wire-host", OperationID: "wire-operation", ToolCallID: "wire-call"},
		RequestDigest: "wire-query", Owner: owner, Command: seam.JobCommand{Command: "wire-test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(l, objects.Store{Root: filepath.Join(root, "objects")}, repo, log)
	if _, err = store.Open(ctx, admission.Job.JobTarget, owner); err != nil {
		t.Fatal(err)
	}
	page, err := store.Read(ctx, seam.JobOutputQuery{JobTarget: admission.Job.JobTarget})
	if err != nil {
		t.Fatal(err)
	}
	assertArrayField(t, page, "parts")
	assertArrayField(t, page.Coverage, "loss_reasons")
	if page.Parts == nil || page.Coverage.LossReasons == nil {
		t.Fatal("public output slices must be non-nil")
	}
}

func assertArrayField(t *testing.T, value any, field string) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields[field]) == "null" || len(fields[field]) == 0 || fields[field][0] != '[' {
		t.Fatalf("%s is not a JSON array: %s", field, fields[field])
	}
}
