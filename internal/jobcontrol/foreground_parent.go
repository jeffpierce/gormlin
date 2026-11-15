package jobcontrol

import (
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The original source row may be unavailable to the second qualification
// after a settings save. Preserve the first qualified parent, compare every
// other identity exactly, and never equate two different known source rows.
func compatibleJobParent(current, original seam.JobParent) bool {
	if current.RouteModel == nil && original.RouteModel == nil {
		a, b := current.Binding.CredentialSourceID, original.Binding.CredentialSourceID
		if a != "" && b != "" && a != b {
			return false
		}
		current.Binding.CredentialSourceID, original.Binding.CredentialSourceID = "", ""
	}
	return reflect.DeepEqual(current, original)
}
