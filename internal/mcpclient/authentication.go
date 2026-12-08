package mcpclient

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type authenticationKey struct{}
type authenticationObservation struct{ status atomic.Int64 }

var errAuthenticationRequired = errors.New("auth_required")

func observeAuthentication(ctx context.Context) (context.Context, *authenticationObservation) {
	observation := &authenticationObservation{}
	return context.WithValue(ctx, authenticationKey{}, observation), observation
}

func (o *rawObserver) observeHTTP(ctx context.Context, method string, status int) {
	if observation, ok := ctx.Value(authenticationKey{}).(*authenticationObservation); ok {
		observation.status.Store(int64(status))
	}
	// Health records actual authentication evidence. Unrelated errors neither
	// prove authentication nor permanently poison classification of future calls.
	// The DELETE that tears a session down is not evidence either: the SDK sends
	// it after a 401 or 403 has failed the connection, and its answer would
	// otherwise read as authentication recovering just as the session ends.
	if method == http.MethodDelete || (!authenticationRejected(status) && (status < 200 || status >= 300)) {
		return
	}
	o.mu.Lock()
	previous := o.authStatus
	o.authStatus, o.authObserved = status, time.Now().UTC()
	o.mu.Unlock()
	if o.log != nil && authenticationRejected(previous) != authenticationRejected(status) {
		decision := "authentication_recovered"
		if authenticationRejected(status) {
			decision = "auth_required"
		}
		o.log.Info("mcp client authentication observation changed", "decision_point", "http_response", "decision", decision, "http_status", status)
	}
	if authenticationRejected(previous) != authenticationRejected(status) {
		o.moved.note("authentication_observed") // the projected state flips between connected and auth_required
	}
}

// authenticationRefused reports whether the last authentication evidence this
// session's transport saw was a 401 or 403.
func (o *rawObserver) authenticationRefused() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return authenticationRejected(o.authStatus)
}

func authenticationRejected(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}

func authenticationError(ctx context.Context, observation *authenticationObservation, err error) error {
	if err == nil {
		return nil
	}
	refused := !originRefused(err) && authenticationRejected(int(observation.status.Load()))
	if ctx.Err() != nil {
		// The SDK fails its connection on a 401 or 403, and a failed connection
		// ends the session, cancelling the call with errSessionEnded. That
		// cancel can land before this check: the answer still says why the
		// call ended. Any other cancel (the person's stop) stays a cancel.
		if refused && errors.Is(context.Cause(ctx), errSessionEnded) {
			return errAuthenticationRequired
		}
		return ctx.Err()
	}
	if refused {
		return errAuthenticationRequired
	}
	return err
}

func isAuthenticationError(err error) bool {
	return errors.Is(err, errAuthenticationRequired) || (err != nil && safeCause(err) == "auth_required")
}

func projectAuthentication(state seam.MCPServerState, entry *serverEntry) seam.MCPServerState {
	if entry.current == nil || entry.preparing != nil || (state.State != "connected" && state.State != "auth_required") {
		return state
	}
	observer := entry.current.observer
	observer.mu.Lock()
	status, observed := observer.authStatus, observer.authObserved
	observer.mu.Unlock()
	if status == 0 {
		return state
	}
	if authenticationRejected(status) {
		state.State, state.Cause = "auth_required", authRequiredMessage
	} else {
		state.State = "connected"
		if state.Cause == authRequiredMessage {
			state.Cause = ""
			entry.current.mu.RLock()
			if entry.current.catalogStale {
				state.Cause = entry.current.catalogCause
			}
			entry.current.mu.RUnlock()
		}
	}
	if observed.After(entry.observed) {
		state.ObservedAt = observed.Format(time.RFC3339Nano)
	}
	return state
}
