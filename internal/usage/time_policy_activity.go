package usage

import "github.com/jeffpierce/gormlin/internal/seam"

// SetTimeActivityQualifier installs the current-host exact-attempt liveness
// authority before the usage store is shared.
func (s *Store) SetTimeActivityQualifier(activity seam.UsageAttemptActivity) {
	s.timeActivity = activity
}
