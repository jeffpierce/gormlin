package config

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The exact Palace-local error keeps config repair usable even without a prior
// native effect. It must not claim the retained-old-effect premise of the generic
// NonBlockingConsumerError when the native registry is actually unavailable.
type palaceProfileEffectError struct {
	cause string
}

func (e *palaceProfileEffectError) Error() string {
	return "Palace profiles are saved but their native effect needs attention (" + e.cause + "). Correct or re-save profiles in Admin."
}

func (b *palaceProfileBinding) effectError(desired []seam.PalaceProfile) error {
	cause := b.cause(desired)
	if cause == "" || cause == "native_differs_from_saved" {
		return nil
	}
	err := &palaceProfileEffectError{cause: cause}
	if b.nativeReady {
		return &NonBlockingConsumerError{Err: err}
	}
	return err
}

// Dispatcher errors are cached per revision. Remove only this owner's stale
// observation and replace it with its current reconciliation result. All other
// consumer errors, including blocking ones, keep their original meaning.
func withoutPalaceProfileErrors(err error) error {
	remaining, _ := filterPalaceProfileError(err)
	return remaining
}

func filterPalaceProfileError(err error) (error, bool) {
	if err == nil {
		return nil, false
	}
	if _, ok := err.(*palaceProfileEffectError); ok {
		return nil, true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var keep []error
		removed := false
		for _, child := range joined.Unwrap() {
			remaining, changed := filterPalaceProfileError(child)
			keep, removed = append(keep, remaining), removed || changed
		}
		if removed {
			return errors.Join(keep...), true
		}
		return err, false
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		child := wrapped.Unwrap()
		remaining, removed := filterPalaceProfileError(child)
		if !removed {
			return err, false
		}
		if remaining == nil {
			return nil, true
		}
		if _, ok := err.(*NonBlockingConsumerError); ok {
			return &NonBlockingConsumerError{Err: remaining}, true
		}
		// Keep other child identities (including cancellation) through a wrapper
		// around a mixed Join. errors.As on the original would discard them all.
		prefix := "configuration consumer: "
		if strings.HasSuffix(err.Error(), child.Error()) {
			prefix = strings.TrimSuffix(err.Error(), child.Error())
		}
		return fmt.Errorf("%s%w", prefix, remaining), true
	}
	return err, false
}
