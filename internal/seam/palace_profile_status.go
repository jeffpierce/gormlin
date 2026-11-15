package seam

import "errors"

// ErrPalaceProfileCatalogChanged prevents automatic retry from replacing a
// newer native edit. Explicit configuration saves are separate write intent.
var ErrPalaceProfileCatalogChanged = errors.New("Palace native profile catalog changed before retry")

// PalaceProfileStatus separates saved edit intent from the native catalog that
// actually routes work. This is a read projection, never a second authority.
type PalaceProfileStatus struct {
	Desired                 []PalaceProfile `json:"desired"`
	NativeState             string          `json:"native_state"` // available, last_known, unavailable
	NativeRevision          uint64          `json:"native_revision"`
	DesiredMatchesEffective bool            `json:"desired_matches_effective"`
	ApplyPending            bool            `json:"apply_pending"`
	Cause                   string          `json:"cause,omitempty"`
}

func ClonePalaceProfileStatus(status PalaceProfileStatus) PalaceProfileStatus {
	status.Desired = ClonePalaceProfiles(status.Desired)
	return status
}
