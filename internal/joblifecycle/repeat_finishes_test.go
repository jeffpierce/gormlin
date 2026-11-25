package joblifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// An archive that stopped part-way (the owner's callback panicked after the files moved) is finished by the
// same archive again, and by the opposite action, instead of being held "uncertain".
func TestOwnedKindRepeatAfterInterruptedArchiveSucceeds(t *testing.T) {
	for _, repeat := range []string{"archive", "unarchive"} {
		t.Run(repeat, func(t *testing.T) {
			svc, jobs, owner, reg := kindFenceFixture(t)
			owner.panicCallback = true
			close(owner.release) // the callback must not wait on the repeat
			if err := jobs.Write(jobfiles.Job{ID: "one", Kind: "fixture", State: jobfiles.StateDone}); err != nil {
				t.Fatal(err)
			}
			func() {
				defer func() {
					if recover() == nil {
						t.Error("missing callback panic")
					}
				}()
				_ = svc.Archive("one", "test")
			}()
			if err := reg.TryClose(); !errors.Is(err, ErrKindRegistrationBusy) {
				t.Fatalf("the unfinished action was forgotten: %v", err)
			}
			owner.panicCallback = false
			var err error
			if repeat == "archive" {
				err = svc.Archive("one", "someone-else")
			} else {
				err = svc.Unarchive("one", "test")
			}
			if err != nil {
				t.Fatalf("%s after an interrupted archive was refused: %v", repeat, err)
			}
			if err = reg.TryClose(); err != nil {
				t.Fatalf("repeat did not clear the unfinished action: %v", err)
			}
		})
	}
}

// A job whose owner could not drop it can still be deleted: nothing holds it until the archive is repeated.
func TestDeleteAfterInterruptedArchiveSucceeds(t *testing.T) {
	svc, jobs, owner := placementFixture(t)
	if err := svc.RegisterDeleteGuard("child", func(context.Context, jobfiles.Job) error { return nil }); err != nil {
		t.Fatal(err)
	}
	owner.fail = true
	if err := svc.Archive("child", "fixture"); err == nil {
		t.Fatal("missing owner failure")
	}
	owner.fail = false
	if err := svc.Delete("child", "fixture"); err != nil {
		t.Fatalf("delete after an interrupted archive was refused: %v", err)
	}
	if _, _, err := jobs.ReadRetained("child"); !jobfiles.IsMissing(err) {
		t.Fatalf("job remains: %v", err)
	}
}

// A delete whose files are gone but whose owner could not drop its copy is finished by delete again, by
// anyone, and the owner's scope is released once.
func TestDeleteAfterInterruptedDeleteSucceeds(t *testing.T) {
	svc, jobs, owner := scopeFixture(t)
	addScopeJob(t, jobs, "a", "scope-a")
	owner.fail = true
	if err := svc.Delete("a", "fixture"); err == nil {
		t.Fatal("missing owner failure")
	}
	owner.mu.Lock()
	owner.fail = false
	owner.mu.Unlock()
	if err := svc.Delete("a", "someone-else"); err != nil {
		t.Fatalf("repeat delete was refused: %v", err)
	}
	if _, _, err := jobs.ReadRetained("a"); !jobfiles.IsMissing(err) {
		t.Fatalf("job remains: %v", err)
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.reserves != 1 || owner.releases != 1 || owner.marks != 2 {
		t.Fatalf("scope accounting: %d %d %d", owner.reserves, owner.releases, owner.marks)
	}
}

// The envelope is already gone but the earlier delete never told the owner and left a sidecar behind: the
// repeat removes the sidecar and finishes the owner's part, in the same call.
func TestDeleteRepeatCleansLeftoverSidecarAndFinishesOwner(t *testing.T) {
	root := t.TempDir()
	files, err := filestore.New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	t.Cleanup(func() { _ = jobs.Close() })
	svc := New(jobs, nil)
	owner := &scopeLifecycleFixture{svc: svc, jobs: jobs, queue: make(chan string, 16)}
	if err = svc.Register("setup-fixture", owner); err != nil {
		t.Fatal(err)
	}
	job := jobfiles.Job{ID: "a", Kind: "setup-fixture", State: jobfiles.StateDone, Title: "scope-a"}
	// The state an interrupted delete leaves: a reserved scope, no envelope, one sidecar.
	mark, release, err := owner.ReserveJobLifecycleNotification(job)
	if err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	svc.pendingDeleteNotices["a"] = &lifecycleNotification{job: job, mark: mark, release: release}
	svc.mu.Unlock()
	sidecar, err := files.Path(jobfiles.KindFolder("setup-fixture") + "/a" + jobfiles.ReviewExt)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(sidecar), 0o755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(sidecar, []byte("left behind\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err = svc.Delete("a", "operator"); err != nil {
		t.Fatalf("repeat delete was refused: %v", err)
	}
	if _, err = os.Stat(sidecar); !os.IsNotExist(err) {
		t.Fatalf("sidecar was left behind: %v", err)
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.releases != 1 || owner.marks != 1 {
		t.Fatalf("owner scope not finished: releases=%d marks=%d", owner.releases, owner.marks)
	}
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if len(svc.pendingDeleteNotices) != 0 {
		t.Fatal("unfinished delete notice was kept")
	}
}
