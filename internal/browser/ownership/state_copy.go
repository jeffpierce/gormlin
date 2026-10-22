package ownership

import "github.com/jeffpierce/gormlin/internal/seam"

func clone(s seam.BrowserOwnership) seam.BrowserOwnership {
	if s.Owner != nil {
		v := *s.Owner
		s.Owner = &v
	}
	if s.PreviousOwner != nil {
		v := *s.PreviousOwner
		s.PreviousOwner = &v
	}
	if s.ExpiresAt != nil {
		v := *s.ExpiresAt
		s.ExpiresAt = &v
	}
	if s.ChangedAt != nil {
		v := *s.ChangedAt
		s.ChangedAt = &v
	}
	return s
}
