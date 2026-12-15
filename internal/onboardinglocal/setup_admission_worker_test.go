package onboardinglocal

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An admission that has answered is over. The next start, sent after that
// answer, must be checked on its own and never told the first one is still
// being checked.
func TestSetupAdmissionAnswerReleasesTheWorkerFirst(t *testing.T) {
	ctx := context.Background()
	m := New(ctx, nil, nil)
	t.Cleanup(m.Close)
	consent := seam.LocalModelSetupConsent{Action: "pull"}
	for i := 0; i < 5000; i++ {
		_, err := m.StartEmbeddingSetupForPrincipal(ctx, "principal", "command", consent)
		var cause *Error
		if !errors.As(err, &cause) || cause.Cause != "setup_storage_unavailable" {
			t.Fatalf("round %d: want setup_storage_unavailable, got %v", i, err)
		}
	}
}
