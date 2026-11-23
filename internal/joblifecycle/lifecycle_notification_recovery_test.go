package joblifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

func TestLifecycleScopeCanceledAfterReservationHasNoEffect(t *testing.T) {
	svc, jobs, owner := scopeFixture(t)
	addScopeJob(t, jobs, "a", "scope-a")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	owner.onReserve = cancel
	if err := svc.DeleteContext(ctx, "a", "fixture"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if _, archived, err := jobs.ReadRetained("a"); err != nil || archived {
		t.Fatalf("cancel changed job: %v %v", archived, err)
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.reserves != 1 || owner.releases != 1 || owner.marks != 0 {
		t.Fatalf("cancel accounting: %d %d %d", owner.reserves, owner.releases, owner.marks)
	}
}
func TestLifecycleScopeOwnerPanicRetainsOriginalReservation(t *testing.T) {
	for _, action := range []string{"archive", "delete"} {
		t.Run(action, func(t *testing.T) {
			svc, jobs, owner := scopeFixture(t)
			addScopeJob(t, jobs, "a", "scope-a")
			owner.panics = true
			func() {
				defer func() {
					if recover() == nil {
						t.Error("missing owner panic")
					}
				}()
				if action == "archive" {
					_ = svc.Archive("a", "fixture")
				} else {
					_ = svc.Delete("a", "fixture")
				}
			}()
			owner.mu.Lock()
			if owner.reserves != 1 || owner.releases != 0 || owner.marks != 1 {
				t.Fatalf("panic lost scope: %d %d %d", owner.reserves, owner.releases, owner.marks)
			}
			owner.panics = false
			owner.mu.Unlock()
			var err error
			if action == "archive" {
				err = svc.Archive("a", "fixture")
			} else {
				err = svc.Delete("a", "fixture")
			}
			if err != nil {
				t.Fatal(err)
			}
			owner.mu.Lock()
			defer owner.mu.Unlock()
			if owner.reserves != 1 || owner.releases != 1 || owner.marks != 2 {
				t.Fatalf("panic retry accounting: %d %d %d", owner.reserves, owner.releases, owner.marks)
			}
		})
	}
}

// The job changed after an attempt that stopped part-way. The next attempt acts on the job as it is now and
// reuses the scope the first attempt reserved; it is not refused.
func TestLifecyclePendingNoticeReusedWhenJobChanged(t *testing.T) {
	svc, jobs, owner := scopeFixture(t)
	addScopeJob(t, jobs, "a", "scope-a")
	owner.fail = true
	if err := svc.Archive("a", "fixture"); err == nil {
		t.Fatal("missing owner failure")
	}
	changed, _, err := jobs.ReadRetained("a")
	if err != nil {
		t.Fatal(err)
	}
	changed.Title = "other-scope"
	if err = jobs.Write(changed); err != nil {
		t.Fatal(err)
	}
	owner.mu.Lock()
	owner.fail = false
	owner.mu.Unlock()
	if err = svc.Archive("a", "fixture"); err != nil {
		t.Fatalf("changed job was refused: %v", err)
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.reserves != 1 || owner.releases != 1 || owner.marks != 2 {
		t.Fatalf("scope accounting: %d %d %d", owner.reserves, owner.releases, owner.marks)
	}
	_ = jobfiles.StateDone
}

func TestLifecycleScopeStaleDeleteReleasesUnusedReservation(t *testing.T) {
	svc, jobs, owner := scopeFixture(t)
	addScopeJob(t, jobs, "a", "scope-a")
	original, _, err := jobs.ReadRetained("a")
	if err != nil {
		t.Fatal(err)
	}
	owner.onReserve = func() {
		current := original
		current.Title = "other"
		if e := jobs.Write(current); e != nil {
			panic(e)
		}
	}
	if err = svc.Delete("a", "fixture"); err == nil {
		t.Fatal("stale delete succeeded")
	}
	current, _, err := jobs.ReadRetained("a")
	if err != nil || current.Title != "other" {
		t.Fatalf("changed job not retained: %+v %v", current, err)
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.reserves != 1 || owner.releases != 1 || owner.marks != 0 {
		t.Fatalf("unused reservation accounting: %d %d %d", owner.reserves, owner.releases, owner.marks)
	}
}
