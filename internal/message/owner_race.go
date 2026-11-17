package message

import "errors"

// ErrOwnerChanged marks an attempt that found another owner already holding the same admission (the person's
// own send took a queued batch first, or another pass is already checking it). The other owner does the work,
// so the attempt has nothing left to do: it is a lost race, not a failure, and is reported at DEBUG.
var ErrOwnerChanged = errors.New("another owner holds this admission")

// ownerChanged keeps each site's own wording while matching ErrOwnerChanged.
type ownerChanged string

func (e ownerChanged) Error() string        { return string(e) }
func (e ownerChanged) Is(target error) bool { return target == ErrOwnerChanged }

// OwnerRaceOnly reports whether err is a lost ownership race and nothing else: every leaf of a joined error
// matches ErrOwnerChanged. A nil error is not a race.
func OwnerRaceOnly(err error) bool {
	if err == nil {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		seen := false
		for _, child := range children {
			if child == nil {
				continue
			}
			if !OwnerRaceOnly(child) {
				return false
			}
			seen = true
		}
		return seen
	}
	return errors.Is(err, ErrOwnerChanged)
}
