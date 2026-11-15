package jobs

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGlobalActionKeyAcrossJobsAndArchive(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	create := func(id, principal string) seam.JobRecord {
		out, err := s.Admit(ctx, seam.JobStartIntent{Producer: seam.JobProducer{OperationID: seam.OpaqueID(id), ToolCallID: seam.OpaqueID("tool-" + id), PrincipalID: seam.OpaqueID(principal), HostID: "host"}})
		if err != nil {
			t.Fatal(err)
		}
		return out.Job
	}
	first, second, other := create("one", "p"), create("two", "p"), create("three", "q")
	actor := func(principal string) seam.JobControlActor {
		return seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: seam.OpaqueID(principal), HostID: "host"}}
	}
	firstCommand := seam.JobCancelCommand{JobTarget: first.JobTarget, CommandID: "same-key", Actor: actor("p")}
	if _, err = s.AdmitCancel(ctx, firstCommand); err != nil {
		t.Fatal(err)
	}
	check := func(target seam.JobTarget, principal string, wantConflict bool) {
		t.Helper()
		release, e := s.acquireGlobalActionKey(ctx, target, seam.OpaqueID(principal), "same-key")
		if release != nil {
			release()
		}
		if (e != nil) != wantConflict {
			t.Fatalf("target %s principal %s: %v", target.JobID, principal, e)
		}
	}
	check(second.JobTarget, "p", true)
	check(first.JobTarget, "p", false)
	check(other.JobTarget, "q", false)
	if err = s.withActions(first.JobTarget, func(dir string) error { return os.Remove(actionIndexPath(dir, "same-key")) }); err != nil {
		t.Fatal(err)
	}
	check(second.JobTarget, "p", true)
	if _, err = s.Settle(ctx, first.JobTarget, first.Owner, seam.JobSettlement{Outcome: seam.JobCancelled, ReasonCode: "cancelled", NoProcessCreated: true}); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Archive(string(first.JobID)); err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	check(second.JobTarget, "p", true)
	if err = h.Jobs.Delete(string(first.JobID), "operator"); err != nil {
		t.Fatal(err)
	}
	check(second.JobTarget, "p", false)
}

func TestGlobalActionKeyLeaseAndInventory(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := h.Jobs.AcquireActionReplayKey(ctx, "p", "same")
	if err != nil {
		t.Fatal(err)
	}
	other, err := h.Jobs.AcquireActionReplayKey(ctx, "p", "other")
	if err != nil {
		t.Fatal(err)
	}
	other()
	wait, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if release, err := h.Jobs.AcquireActionReplayKey(wait, "p", "same"); err == nil {
		release()
		t.Fatal("same key was not serialized")
	}
	first()
	release, err := h.Jobs.AcquireActionReplayKey(ctx, "p", "same")
	if err != nil {
		t.Fatal(err)
	}
	release()
	s := NewStore(h, nil)
	before := h.Jobs.InventoryVersion()
	job, err := s.Admit(ctx, seam.JobStartIntent{Producer: seam.JobProducer{OperationID: "op", ToolCallID: "tool"}})
	if err != nil {
		t.Fatal(err)
	}
	if h.Jobs.InventoryVersion() <= before {
		t.Fatal("creation did not change inventory version")
	}
	var wg sync.WaitGroup
	wg.Add(2)
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			defer wg.Done()
			r, e := s.acquireGlobalActionKey(ctx, job.Job.JobTarget, "p", "parallel")
			if r != nil {
				r()
			}
			results <- e
		}()
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestConcurrentGlobalActionKeyDoesNotDuplicate(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	var targets [2]seam.JobTarget
	for i := range targets {
		a, e := s.Admit(ctx, seam.JobStartIntent{Producer: seam.JobProducer{OperationID: seam.OpaqueID(fmt.Sprintf("op-%d", i)), ToolCallID: seam.OpaqueID(fmt.Sprintf("tool-%d", i)), PrincipalID: "p", HostID: "host"}})
		if e != nil {
			t.Fatal(e)
		}
		targets[i] = a.Job.JobTarget
	}
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "host"}}
	start := make(chan struct{})
	result := make(chan error, 2)
	for _, target := range targets {
		go func(target seam.JobTarget) {
			<-start
			_, e := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: target, CommandID: "same", Actor: actor})
			result <- e
		}(target)
	}
	close(start)
	first, second := <-result, <-result
	if (first == nil) == (second == nil) {
		t.Fatalf("exactly one target should admit: %v / %v", first, second)
	}
}

func TestGlobalActionKeySurvivesConcurrentArchive(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	create := func(op string) seam.JobRecord {
		a, e := s.Admit(ctx, seam.JobStartIntent{Producer: seam.JobProducer{OperationID: seam.OpaqueID(op), ToolCallID: "tool", PrincipalID: "p", HostID: "host"}})
		if e != nil {
			t.Fatal(e)
		}
		return a.Job
	}
	first, second := create("first"), create("second")
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "host"}}
	if _, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: first.JobTarget, CommandID: "same", Actor: actor}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Settle(ctx, first.JobTarget, first.Owner, seam.JobSettlement{Outcome: seam.JobCancelled, ReasonCode: "cancelled", NoProcessCreated: true}); err != nil {
		t.Fatal(err)
	}
	moving := make(chan error, 1)
	go func() {
		for i := 0; i < 12; i++ {
			if e := h.Jobs.Archive(string(first.JobID)); e != nil {
				moving <- e
				return
			}
			if e := h.Jobs.Unarchive(string(first.JobID)); e != nil {
				moving <- e
				return
			}
		}
		moving <- nil
	}()
	for i := 0; i < 12; i++ {
		release, e := s.acquireGlobalActionKey(ctx, second.JobTarget, "p", "same")
		if release != nil {
			release()
		}
		if e == nil {
			t.Fatal("concurrent archive hid an existing action key")
		}
	}
	if err = <-moving; err != nil {
		t.Fatal(err)
	}
}
