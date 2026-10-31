//go:build windows

package singleinstance

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
}

// The whole point of this seam is that a second gormlin.exe reaches the running
// one instead of becoming a second host. This exercises the real OS objects - the
// named mutex ruling and the named pipe handoff - rather than a fake.
func TestSecondClaimIsSecondaryAndItsForwardArrives(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".gormlin-roundtrip")
	log := quietLogger()

	primary, err := Acquire(root, log)
	if err != nil {
		t.Fatalf("acquire primary: %v", err)
	}
	defer primary.Close()
	if !primary.Primary() {
		t.Fatalf("first claim reported role %q", primary.Role())
	}

	second, err := Acquire(root, log)
	if err != nil {
		t.Fatalf("acquire second: %v", err)
	}
	defer second.Close()
	if second.Role() != RoleSecondary {
		t.Fatalf("second claim reported role %q; two primaries would put two hosts on one data root", second.Role())
	}

	const payload = "gormlin://alert/open?event_id=hold%3Ahold-7f3a&event_kind=dag%3Atask_holding&hold_generation=1&hold_id=hold-7f3a"
	if err = Forward(root, payload, 2*time.Second, log); err != nil {
		t.Fatalf("forward: %v", err)
	}
	select {
	case got := <-primary.Activations():
		if got != payload {
			t.Fatalf("the primary received %q, want %q", got, payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the forwarded activation never reached the primary; the operator's click would lead nowhere")
	}
}

// A distinct data root is a distinct host. Forwarding to one must never land in
// the other, and the absence of a host must be reported, not guessed at.
func TestForwardToAnotherRootReportsNoPrimary(t *testing.T) {
	base := t.TempDir()
	log := quietLogger()
	primary, err := Acquire(filepath.Join(base, "root-a"), log)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer primary.Close()

	if err = Forward(filepath.Join(base, "root-b"), "gormlin://alert/open?event_id=x", 500*time.Millisecond, log); err != ErrNoPrimary {
		t.Fatalf("forward to an unowned root returned %v, want ErrNoPrimary", err)
	}
	select {
	case got := <-primary.Activations():
		t.Fatalf("an activation for another data root reached this host: %q", got)
	case <-time.After(200 * time.Millisecond):
	}
}

// Close must release the name so the next launch can become primary; a listener
// parked in accept must not hold it.
func TestCloseReleasesTheNameForTheNextLaunch(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".gormlin-release")
	log := quietLogger()
	first, err := Acquire(root, log)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err = first.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err = first.Close(); err != nil {
		t.Fatalf("second close is not idempotent: %v", err)
	}
	next, err := Acquire(root, log)
	if err != nil {
		t.Fatalf("re-acquire: %v", err)
	}
	defer next.Close()
	if !next.Primary() {
		t.Fatalf("after release the next launch reported role %q", next.Role())
	}
}
