package defaultbrowser

import (
	"context"
	"os"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// State is the OS's current answer; see seam.DefaultBrowserState.
type State = seam.DefaultBrowserState

// identityEnv overrides the OS-visible registration name (ProgId, registered
// application, bundle-independent id). It exists so a witness can register
// under a throwaway name and remove it again without touching the real
// default browser; leave it unset in normal use.
const identityEnv = "GORMLIN_DEFAULT_BROWSER_ID"

// appName is the registration name when no override is set.
const appName = "Gormlin"

// identity is the single name every OS registration is keyed by.
func identity() string {
	if v := strings.TrimSpace(os.Getenv(identityEnv)); v != "" {
		return v
	}
	return appName
}

// Registration is the receipt of one Register call.
type Registration struct {
	// Where names the registry key or desktop file written (or the bundle
	// declaration that makes the OS offer Gormlin).
	Where string
	// Changed is false when the OS already held exactly this registration.
	Changed bool
	// Detail is extra platform evidence for the receipt, e.g. which Exec quoting form
	// was written on Linux.
	Detail string
}

// Outcome words for MakeDefault, shown to the operator and logged.
const (
	OutcomeSettingsOpened = "settings_opened"
	OutcomeRequested      = "requested"
	OutcomeSet            = "set"
	OutcomeAlreadyDefault = "already_default"
)

func newState(platform string, method seam.DefaultBrowserMethod) State {
	return State{Supported: method != seam.DefaultBrowserNone, Platform: platform, Method: method}
}

// ctxErr keeps context handling uniform in the platform files.
func ctxErr(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}
