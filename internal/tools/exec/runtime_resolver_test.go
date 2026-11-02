package exec

import (
	"context"
	"testing"
)

// The default runtime resolves with no accepted configuration revision in the
// call context: exec must not depend on a pinned revision.
func TestPrepareResolvesDefaultRuntimeWithoutPinnedRevision(t *testing.T) {
	tool := NewWithRuntimeResolver(func(context.Context) (Table, error) {
		table := newTable()
		id := defaultRuntimeID()
		table.setResolved(id, Runtime{ID: id, Path: "default-shell", Source: SourceConfig, Argv: func(command string) []string { return []string{command} }})
		return table, nil
	}, nil, nil)
	prepared, err := tool.Prepare(context.Background(), Params{Command: "echo hi", Workdir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Spec.Executable != "default-shell" || prepared.Runtime != string(defaultRuntimeID()) {
		t.Fatalf("prepared = %#v", prepared)
	}
}
