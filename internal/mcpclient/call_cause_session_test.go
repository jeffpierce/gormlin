package mcpclient

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// When the SDK fails the connection, the session ends at once and stops the
// call too. Which comes first was a race (TestRejectedResumeKeepsTheDeliveredCallUnknown
// failed about 1 in 40 on 5997f0b as "cancelled"): the stop the failure
// caused is never the cause when the call's own wire shows the failure. A
// session that ended with nothing on the wire still reads as a stop.
func TestSessionEndDoesNotHideTheWiresCause(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errSessionEnded)
	failed := wireSnapshot{status: http.StatusOK, accepted: true, resumeStatus: http.StatusUnauthorized}
	if end := classifyWire(ctx, failed, errors.New("connection failed")); end.cause.Type != "auth_required" {
		t.Fatalf("a refused resume read as %+v", end.cause)
	}
	if end := classifyWire(ctx, wireSnapshot{status: http.StatusOK, accepted: true}, errors.New("closed")); end.cause.Type != "cancelled" {
		t.Fatalf("a session end with a clean wire read as %+v", end.cause)
	}
	stopped, stop := context.WithCancel(context.Background())
	stop()
	if end := classifyWire(stopped, failed, errors.New("connection failed")); end.cause.Type != "cancelled" {
		t.Fatalf("the caller's own stop read as %+v", end.cause)
	}
}
