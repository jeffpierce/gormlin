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
	b.stop = context.AfterFunc(ctx, func() { b.end(ctx.Err()) })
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
	b.end(nil)
	return err
}

// end settles the attempt from what the caller saw. budgetErr is set when the
// call's budget ended before the body was closed.
func (b *heldBody) end(budgetErr error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ended {
		return
	}
	b.ended = true
	u := b.unit
	u.Set("body_bytes", b.n)
	u.Set("body_read_complete", b.eof)
	var err error
	switch {
	case b.readErr != nil:
		err = b.readErr
		u.SetOutcome(seam.UnitOutcomeFailed)
		u.SetCause(seam.Cause{Source: "provider.http", Type: "body_read_failed", Phase: seam.PhaseTransport,
			Detail: "Reading the answer from " + b.route + " failed partway.", Chain: []string{b.readErr.Error()}})
	case budgetErr != nil && !b.eof:
		err = budgetErr
		u.Set("budget_ended_before_close", true)
	case b.status >= 400 && b.status < 500 && !retryStatus(b.status):
		// The origin declined the read; the caller maps the status.
		u.SetOutcome(seam.UnitOutcomeRefused)
		u.SetCause(seam.Cause{Source: "provider.http", Type: clientStatusType(b.status), Phase: seam.PhaseProvider,
			Retryability: seam.RetryExplicitPolicyOnly, Detail: "HTTP " + strconv.Itoa(b.status) + " from " + b.route})
	}
	u.End(&err)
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
