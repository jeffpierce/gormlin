package diaghost

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLoggingSourceRunsOutsideServiceLock(t *testing.T) {
	service := New(nil, "fixture", "")
	state := seam.HostLoggingDiagnostics{EvidenceLoss: "synthetic prior failed write"}
	service.SetLoggingSource(state, func() seam.HostLoggingDiagnostics {
		service.SetLoggingState(state) // reentry would deadlock under the read lock
		return state
	})
	done := make(chan seam.HostLoggingDiagnostics, 1)
	go func() { current, _ := service.CurrentLoggingState(); done <- current }()
	select {
	case current := <-done:
		if current.EvidenceLoss != state.EvidenceLoss || current.RuntimeError != "" {
			t.Fatalf("state=%+v", current)
		}
	case <-time.After(time.Second):
		t.Fatal("live reader called under service lock")
	}
}
