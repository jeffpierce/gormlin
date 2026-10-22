package credentialauthority

import (
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSourceObservationFailureAllowlist(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "wrapped refresh requirement",
			err: fmt.Errorf("adapter wrapper: %w", seam.TypedError{
				Code:            seam.CodeCredentialUnavailable,
				UnderlyingCause: seam.UnderlyingCause{Type: "vendor_refresh_required"},
			}),
			want: "credential_refresh_required",
		},
		{
			name: "source snapshot unavailable",
			err: seam.TypedError{
				Code:            seam.CodeCredentialUnavailable,
				UnderlyingCause: seam.UnderlyingCause{Type: "credential_snapshot_unavailable"},
			},
			want: "credential_source_unavailable",
		},
		{
			name: "unknown typed cause",
			err: seam.TypedError{
				Code:            seam.CodeCredentialUnavailable,
				UnderlyingCause: seam.UnderlyingCause{Type: "credential_snapshot_contains_secret_material"},
			},
			want: "source_observation_failed",
		},
		{
			name: "raw error",
			err:  fmt.Errorf("credential file C:\\private\\auth has bearer material"),
			want: "source_observation_failed",
		},
		{
			name: "wrong typed code",
			err: seam.TypedError{
				Code:            seam.CodeRouteUnavailable,
				UnderlyingCause: seam.UnderlyingCause{Type: "vendor_refresh_required"},
			},
			want: "source_observation_failed",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := sourceObservationFailure(test.err); got != test.want {
				t.Fatalf("sourceObservationFailure() = %q, want %q", got, test.want)
			}
		})
	}
}
