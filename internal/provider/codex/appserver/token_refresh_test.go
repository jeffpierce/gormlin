package appserver

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRefreshDependencyCauseIsNotCollapsed(t *testing.T) {
	dependency := seam.TypedError{UnderlyingCause: seam.UnderlyingCause{
		Source: "provider.codex.auth", Type: "refresh_child_start_failed",
		ProviderStatus: "errno:2", CauseChain: []string{"stage:appserver_dial", "cause:os_operation_failed"},
	}}
	got := classifiedRefreshError(dependency)
	if got == nil || got.Cause != "refresh_child_start_failed" || got.ProviderStatus != "errno:2" || len(got.CauseChain) != 2 {
		t.Fatalf("classified refresh error = %+v", got)
	}
}
