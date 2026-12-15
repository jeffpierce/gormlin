//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRetryRefusedEmptyJob(t *testing.T) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	self := windows.CurrentProcess()
	var noAccess windows.Handle
	if err := windows.DuplicateHandle(self, job, self, &noAccess, 0, false, 0); err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(noAccess)
	p := &process{job: noAccess, log: slog.Default()}
	if err := p.Terminate(context.Background()); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("no-access handle returned %v", err)
	}
	// Same empty job, with its original handle for the second request.
	p.job = job
	if err := p.Terminate(context.Background()); err != nil {
		t.Fatalf("fresh stop reused the earlier refusal: %v", err)
	}
	p.job = noAccess
	if err := p.Terminate(context.Background()); err != nil {
		t.Fatalf("confirmed request was reissued: %v", err)
	}
}
