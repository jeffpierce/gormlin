package mcpclient

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// The SDK fails its connection when a call's POST is answered 401 or 403, and
// a failed connection ends the session, which cancels the call's context with
// errSessionEnded. When that cancel lands before the round reads the answer,
// the answer still says why the call ended: authentication was refused. Only
// the person's own stop (or another cancel) turns the round into a cancel.
func TestAuthenticationErrorKeepsTheRefusalWhenTheSessionEndedUnderIt(t *testing.T) {
	sdkErr := errors.New(`sending "tools/call": Unauthorized`)
	for _, tc := range []struct {
		name   string
		cause  error
		status int
		want   error
	}{
		{name: "session ended after a 401", cause: errSessionEnded, status: http.StatusUnauthorized, want: errAuthenticationRequired},
		{name: "session ended after a 403", cause: errSessionEnded, status: http.StatusForbidden, want: errAuthenticationRequired},
		{name: "session ended with no refusal", cause: errSessionEnded, status: http.StatusBadGateway, want: context.Canceled},
		{name: "person stopped the call after a 401", cause: context.Canceled, status: http.StatusUnauthorized, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent, cancel := context.WithCancelCause(context.Background())
			ctx, observation := observeAuthentication(parent)
			observation.status.Store(int64(tc.status))
			cancel(tc.cause)
			got := authenticationError(ctx, observation, sdkErr)
			if !errors.Is(got, tc.want) {
				t.Fatalf("authenticationError = %v, want %v", got, tc.want)
			}
		})
	}
}
