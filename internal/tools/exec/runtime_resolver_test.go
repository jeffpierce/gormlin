package exec

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestPrepareUsesTheAcceptedRevisionRuntimeTable(t *testing.T) {
	want := seam.ConfigRevisionInt(42)
	var received seam.ConfigRevision
	tool := NewWithRuntimeResolver(func(_ context.Context, revision seam.ConfigRevision) (Table, error) {
		received = revision
		table := newTable()
		id := defaultRuntimeID()
		table.setResolved(id, Runtime{ID: id, Path: "accepted-shell", Source: SourceConfig, Argv: func(command string) []string { return []string{command} }})
		return table, nil
	}, nil)
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{ConfigRevision: want})
	prepared, err := tool.Prepare(ctx, Params{Command: "echo accepted", Workdir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if received.String() != want.String() || prepared.Spec.Executable != "accepted-shell" || prepared.Runtime != string(defaultRuntimeID()) {
		t.Fatalf("prepared = %#v, resolver revision %q; want accepted %q and accepted-shell", prepared, received.String(), want.String())
	}
}

func TestRuntimeResolverDoesNotGuessMissingAcceptedRevision(t *testing.T) {
	called := false
	tool := NewWithRuntimeResolver(func(context.Context, seam.ConfigRevision) (Table, error) {
		called = true
		return newTable(), nil
	}, nil)
	_, err := tool.tableFor(context.Background())
	if err == nil || called {
		t.Fatalf("missing revision error = %v, resolver called %v", err, called)
	}
}
