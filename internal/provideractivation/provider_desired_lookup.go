package provideractivation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func desiredCredential(desired providerconfig.Desired, reference seam.CredentialReferenceID) (providerconfig.CredentialReference, bool) {
	for _, candidate := range desired.Credentials {
		if candidate.ID == string(reference) {
			return candidate, true
		}
	}
	return providerconfig.CredentialReference{}, false
}

func sameExpiry(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Equal(*right)
}
