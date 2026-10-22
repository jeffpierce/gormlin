package alerts

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ToastNotice is one native notification: the operator text plus the exact
// event it was raised for. The identity travels with the notice so a delivered
// toast names the event it came from rather than a category.
type ToastNotice struct {
	Title string
	Body  string
	Event seam.AlertEvent
}

const (
	// ToastGroup collects Gormlin's notifications in the Action Center so the OS
	// replaces a re-raised event instead of stacking duplicates of it.
	ToastGroup = "gormlin-alerts"

	// maxToastLaunchBytes keeps the activation identity well inside the platform
	// launch-argument limit. Optional coordinates are dropped before identity.
	maxToastLaunchBytes = 1024
)

// ToastActionContent is the operator-facing label on the notification's action.
// It is a control that now leads somewhere: activation.go registers the
// protocol, internal/singleinstance routes the click to the running host, and
// Authority.Activate resolves it to an exact event.
const ToastActionContent = "Open in Gormlin"

// ToastTag is the platform notification identity for an event. The OS bounds a
// tag to 64 characters and event ids are unbounded ledger coordinates, so the
// tag is a digest of the event id rather than a truncation of it: a truncation
// would let two different events collide and replace one another. Receipts log
// the event id and this tag together so a delivered toast is traceable.
func ToastTag(eventID string) string {
	sum := sha256.Sum256([]byte(eventID))
	return hex.EncodeToString(sum[:16])
}
