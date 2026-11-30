package dag

import (
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
)

// openDAGTestHomes closes the jobs owner and waits for its active-set
// persister before TempDir removes the root. Registering cleanup after
// t.TempDir makes this run immediately before testing.T's directory cleanup.
func openDAGTestHomes(t *testing.T, log *slog.Logger) (*homes.Homes, error) {
	t.Helper()
	return openDAGTestHomesAtRoot(t, t.TempDir(), log)
}

func openDAGTestHomesAtRoot(t *testing.T, root string, log *slog.Logger) (*homes.Homes, error) {
	t.Helper()
	h, err := homes.Open(root, log)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() {
		if err := h.Jobs.FlushActiveSet(5 * time.Second); err != nil {
			t.Errorf("save the jobs active set before the temporary directory is removed: %v", err)
		}
		if err := h.Close(); err != nil {
			t.Errorf("close the jobs home before the temporary directory is removed: %v", err)
		}
	})
	return h, nil
}
