package dag

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// A Cancel's fence save collided with the killed child's own job file write,
// which holds the jobs-home lock through its sync; the pinned run writer only
// try-locks it and answered "job finalization is busy" (gormlin_bugs:282).
// The writer is refused busy here the way lockAttempt refuses it: before it is
// entered, with the pin untouched.
func TestControlFenceWaitsOutBusyJobsLock(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	s := &Store{homes: h, log: slog.New(slog.NewTextHandler(&logs, nil))}
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now()}
	if err := s.persist(run); err != nil {
		t.Fatal(err)
	}
	real := pinnedRunWrite
	t.Cleanup(func() { pinnedRunWrite = real })
	for _, wait := range []*fenceWait{nil, {action: "cancel", commandID: "cmd"}} {
		calls := 0
		pinnedRunWrite = func(ctx context.Context, a *runWriteAttempt) (bool, bool, error) {
			if calls++; calls <= 3 {
				return false, false, jobfiles.ErrFinalizationBusy
			}
			return real(ctx, a)
		}
		_, expected, err := s.exactRun(run.RunID)
		if err != nil {
			t.Fatal(err)
		}
		finish, err := s.beginExactRunWrite(run.RunID)
		if err != nil {
			t.Fatal(err)
		}
		var notices []func()
		next, _ := cloneRun(run)
		next.Title = "fenced"
		attempted, err := s.persistExactRunWait(expected, next, &notices, false, wait)
		finish()
		flushRunNotices(&notices)
		if wait == nil {
			if attempted || calls != 1 || !errors.Is(err, jobfiles.ErrFinalizationBusy) {
				t.Fatalf("plain save: attempted=%v calls=%d err=%v, want one busy refusal", attempted, calls, err)
			}
			continue
		}
		if attempted || err != nil || calls != 4 {
			t.Fatalf("fence save: attempted=%v calls=%d err=%v, want saved on the 4th try", attempted, calls, err)
		}
		saved, _, err := s.exactRun(run.RunID)
		if err != nil || saved.Title != "fenced" {
			t.Fatalf("fence not saved: %+v err=%v", saved, err)
		}
		line := logs.String()
		for _, want := range []string{"DAG control fence waited for another job write", "action=cancel", "command_id=cmd", "retries=3", "outcome=saved"} {
			if !strings.Contains(line, want) {
				t.Fatalf("fence wait receipt lacks %q: %s", want, line)
			}
		}
	}
}
