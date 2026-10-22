package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ExecRuntimeStateReader reads host-observed runtime state for one exact
// configuration revision. It does not choose which revision an operation uses.
type ExecRuntimeStateReader func(context.Context, uint64) (seam.ExecRuntimeSnapshot, error)

// SetExecRuntimeStateReader installs the host-owned runtime observation reader.
func (a *Authority) SetExecRuntimeStateReader(reader ExecRuntimeStateReader) {
	a.mu.Lock()
	a.execRuntimeStateReader = reader
	a.mu.Unlock()
}

func (a *Authority) execRuntimeState(ctx context.Context, revision uint64) (*seam.ExecRuntimeSnapshot, error) {
	a.mu.RLock()
	reader := a.execRuntimeStateReader
	a.mu.RUnlock()
	if reader == nil {
		return nil, nil
	}
	state, err := reader(ctx, revision)
	if err != nil {
		return nil, err
	}
	state.Runtimes = append([]seam.ExecRuntimeObservation(nil), state.Runtimes...)
	return &state, nil
}

func cloneExecRuntimes(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	clone := make(map[string]string, len(values))
	for key, value := range values {
		clone[key] = value
	}
	return clone
}
