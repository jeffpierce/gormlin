package readhttp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// heldBody keeps the final attempt's unit open while its caller reads the
// answer: the event is written when the body is closed (or the call's budget
// ends first), with the bytes read and any read error, so a 4xx or a body that
// broke mid-read is that attempt's outcome rather than a completed GET.
type heldBody struct {
	io.ReadCloser
	unit   *diag.Unit
	status int
	route  string
	stop   func() bool

	mu      sync.Mutex
	n       int64
	eof     bool
	readErr error
	ended   bool
}

// holdUntilClose hands response to the caller with its attempt unit still
// open; the returned end settles and writes the event (once).
func holdUntilClose(ctx context.Context, unit *diag.Unit, response *http.Response, route string) {
	b := &heldBody{ReadCloser: response.Body, unit: unit, status: response.StatusCode, route: route}
	// A caller that never closes the body still gets its event when the
	// call's budget ends.
	b.stop = context.AfterFunc(ctx, func() { b.end(ctx.Err(), nil) })
	response.Body = b
}

func (b *heldBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.mu.Lock()
	b.n += int64(n)
	if errors.Is(err, io.EOF) {
		b.eof = true
	} else if err != nil && b.readErr == nil {
		b.readErr = err
	}
	b.mu.Unlock()
	return n, err
}

func (b *heldBody) Close() error {
	err := b.ReadCloser.Close()
	b.stop()
	b.end(nil, err)
	return err
}

// end settles the attempt from what the caller saw. budgetErr is set when the
// call's budget ended before the body was closed; closeErr is the body's own
// Close error, kept on the event (a close that fails after a full read does
// not change the outcome).
func (b *heldBody) end(budgetErr, closeErr error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ended {
		return
	}
	b.ended = true
	u := b.unit
	u.Set("body_bytes", b.n)
	u.Set("body_read_complete", b.eof)
	if closeErr != nil {
		u.Set("body_close_error", transportKind(closeErr))
	}
	var err error
	switch {
	case b.readErr != nil && stoppedByContext(b.readErr):
		// The caller's context ended the read: cancelled or timed out, not a
		// broken connection.
		err = b.readErr
		u.SetOutcome(stopOutcome(b.readErr))
		u.SetCause(stopCause(b.route, "body_read", b.readErr))
	case b.readErr != nil:
		err = b.readErr
		c := transportCause(b.route, b.readErr)
		c.Type, c.Detail = "body_read_failed", "Reading the answer from "+b.route+" failed partway ("+transportKind(b.readErr)+")."
		u.SetOutcome(seam.UnitOutcomeFailed)
		u.SetCause(c)
	case budgetErr != nil && !b.eof:
		err = budgetErr
		u.Set("budget_ended_before_close", true)
		u.SetOutcome(stopOutcome(budgetErr))
		u.SetCause(stopCause(b.route, "budget_ended_before_close", budgetErr))
	case b.status >= 400 && b.status < 500 && !retryStatus(b.status):
		// The origin declined the read; the caller maps the status.
		u.SetOutcome(seam.UnitOutcomeRefused)
		u.SetCause(seam.Cause{Source: "provider.http", Type: clientStatusType(b.status), Phase: seam.PhaseProvider,
			Retryability: seam.RetryExplicitPolicyOnly, Detail: "HTTP " + strconv.Itoa(b.status) + " from " + b.route})
	case closeErr != nil && !b.eof:
		// The caller closed early and the close itself failed: the answer was
		// not fully read and the connection did not shut cleanly.
		err = closeErr
		c := transportCause(b.route, closeErr)
		c.Type, c.Detail = "body_close_failed", "Closing the partly read answer from "+b.route+" failed."
		u.SetCause(c)
	}
	u.End(&err)
}

func stoppedByContext(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func stopOutcome(err error) seam.UnitOutcome {
	if errors.Is(err, context.DeadlineExceeded) {
		return seam.UnitOutcomeTimeout
	}
	return seam.UnitOutcomeCancelled
}

func stopCause(route, stage string, err error) seam.Cause {
	c := seam.Cause{Source: "provider.http", Type: stage + "_cancelled", Phase: seam.PhaseCancellation,
		Code: seam.CodeCancelled, Detail: "The read of " + route + " was cancelled before the answer was complete."}
	if errors.Is(err, context.DeadlineExceeded) {
		c.Type, c.Code = stage+"_timeout", ""
		c.Detail = "The read of " + route + " ran out of time before the answer was complete."
	}
	return c
}

func clientStatusType(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	}
	return "client_status"
}
