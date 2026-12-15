package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"testing"
	"time"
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

// Dot on #80: the call's reply said auth_required, but Admin's status for the
// server still ended failed / connection_lost. The SDK fails its connection on
// the 401 or 403, the session-end hook detaches the session with the generic
// cause, and the auth mark then finds no session to update (or is overwritten
// by the end that follows it). The refusal is what ended the session, so the
// server's final status says authentication is required, whichever lands first.
func TestSessionEndedByAnAuthenticationRefusalShowsAuthRequired(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, _ json.RawMessage, _ string) { w.WriteHeader(status) }))
			if err := rig.call(context.Background(), "echo"); err == nil || err.Error() != authRequiredMessage {
				t.Fatalf("call reply = %v, want %q", err, authRequiredMessage)
			}
			// The final status is the one after the session has ended.
			deadline := time.Now().Add(10 * time.Second)
			for {
				rig.manager.mu.Lock()
				entry := rig.manager.servers["fixture"]
				ended := entry != nil && entry.current == nil
				rig.manager.mu.Unlock()
				if ended {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the session did not end after the refusal")
				}
				time.Sleep(5 * time.Millisecond)
			}
			states, err := rig.manager.Status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(states) != 1 || states[0].State != "auth_required" || states[0].Cause != authRequiredMessage {
				t.Fatalf("final status = %+v, want auth_required with the operator-facing cause", states)
			}
		})
	}
}
