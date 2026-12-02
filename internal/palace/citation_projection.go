package palace

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// citationProjection coordinates bounded, overlapping-scope reads. No
// citation results survive a request; only admission and lease accounting
// are shared.
type citationProjection struct {
	source ProjectionSource

	mu            sync.RWMutex
	gates         map[string]*citationRebuildGate
	budgetEntries int
	budgetBytes   int
}

func newCitationProjection(source ProjectionSource) *citationProjection {
	return &citationProjection{source: source}
}

func sameScope(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func errorCause(err error) string {
	if typed, ok := err.(seam.TypedError); ok {
		return typed.UnderlyingCause.Type
	}
	return err.Error()
}
