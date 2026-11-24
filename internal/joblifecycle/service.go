// Package joblifecycle is the one place a job is archived, unarchived or
// deleted. jobfiles moves the files; this package then makes every in-process
// copy of that job's state agree, by asking the owner of the job's declared
// kind to drop or pick the job back up. Every action is an operator, agent or
// storage-sweep action (the "by" of its log line says which); the sweep archives
// by age and deletes only through DeleteArchived.
package joblifecycle

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Syncer is a kind owner's in-process copy of its jobs.
type Syncer interface {
	// JobDropped forgets a job that left the active view (archived or deleted).
	JobDropped(id string, deleted bool) error
	// JobRestored picks an unarchived job back up.
	JobRestored(job jobfiles.Job) error
}

// DeletedSnapshotObserver invalidates owner views using the retained envelope
// after file removal, including for jobs that were already archived.
type DeletedSnapshotObserver interface {
	JobDeleted(jobfiles.Job)
}

// ArchivedDeliveryReviewer projects kind-owned delivery evidence from the
// retained envelope without changing it or holding a job placement lock.
type ArchivedDeliveryReviewer interface {
	ArchivedJobDeliveryReview(context.Context, jobfiles.Job) (string, error)
}

// Uncached is the Syncer of a kind that keeps no in-process copy and reads the
// jobs home each time (goals).
type Uncached struct{}

func (Uncached) JobDropped(string, bool) error  { return nil }
func (Uncached) JobRestored(jobfiles.Job) error { return nil }

// ArchivedJob is one row of the Archived view; the wire shape lives in seam.
type ArchivedJob = seam.ArchivedJob

// Service serializes lifecycle actions and fans each out to the kind owner.
type Service struct {
	jobs *jobfiles.Store
	log  *slog.Logger

	mu                      sync.Mutex
	syncers                 map[string]Syncer
	deleteGuards            map[string][]DeleteGuard
	deleteFences            map[string]DeleteFence
	pendingDeletes          map[string]jobfiles.Job // Retry owner reconciliation after the final envelope removal.
	pendingPlacementNotices map[string]*lifecycleNotification
	pendingDeleteNotices    map[string]*lifecycleNotification
	archivePrincipals       map[string]func(jobfiles.Job) (seam.OpaqueID, error)
	archiveCursorKey        []byte
	archiveOwnerRevision    uint64
	ownedKinds              map[string]*KindRegistration
	later                   []func() // INFO lines queued under mu, see logLater
}

func New(jobs *jobfiles.Store, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{jobs: jobs, log: log, syncers: map[string]Syncer{}, deleteGuards: map[string][]DeleteGuard{}, deleteFences: map[string]DeleteFence{}, pendingDeletes: map[string]jobfiles.Job{}, pendingPlacementNotices: map[string]*lifecycleNotification{}, pendingDeleteNotices: map[string]*lifecycleNotification{}, archivePrincipals: map[string]func(jobfiles.Job) (seam.OpaqueID, error){}, archiveCursorKey: []byte(seam.NewOpaqueID())}
}

// RegisterArchivePrincipal binds each kind's retained owner qualification.
func (s *Service) RegisterArchivePrincipal(kind string, read func(jobfiles.Job) (seam.OpaqueID, error)) error {
	if kind == "" || read == nil {
		return fmt.Errorf("archive principal requires a kind and owner")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.archivePrincipals[kind]; exists {
		return fmt.Errorf("archive principal already registered")
	}
	if s.ownedKinds[kind] != nil {
		return fmt.Errorf("archive principal belongs to an owned registration")
	}
	s.archivePrincipals[kind] = read
	s.archiveOwnerRevision++
	return nil
}

// JobFiles returns the exact jobs authority this service commits through.
func (s *Service) JobFiles() *jobfiles.Store { return s.jobs }

// DeleteGuard proves that deleting one exact retained envelope will not remove
// an owed result. Verification runs without the jobfiles placement lock.
type DeleteGuard func(context.Context, jobfiles.Job) error

// DeleteFence performs the kind's local evidence recheck while acquiring any
// owner lease needed to keep that evidence stable until final file removal.
// It returns a release called before owner reconciliation or notifications.
type DeleteFence func(context.Context, jobfiles.Job) (release func(), err error)

// SetDeleteFence composes or replaces one kind's evidence owner.
func (s *Service) SetDeleteFence(kind string, fence DeleteFence) error {
	if kind == "" || fence == nil {
		return fmt.Errorf("job deletion fence requires a kind and owner")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ownedKinds[kind] != nil {
		return fmt.Errorf("job deletion fence belongs to an owned registration")
	}
	s.deleteFences[kind] = fence
	return nil
}

// RegisterDeleteGuard adds a kind owner's evidence to the deletion path.
func (s *Service) RegisterDeleteGuard(kind string, guard DeleteGuard) error {
	if kind == "" || guard == nil {
		return fmt.Errorf("job deletion verification requires a kind and owner")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ownedKinds[kind] != nil {
		return fmt.Errorf("job deletion guard belongs to an owned registration")
	}
	s.deleteGuards[kind] = append(s.deleteGuards[kind], guard)
	return nil
}

// Register binds the owner of a job kind. A kind registers once.
func (s *Service) Register(kind string, sy Syncer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.syncers[kind]; dup {
		return fmt.Errorf("joblifecycle: kind %q already has an owner", kind)
	}
	s.syncers[kind] = sy
	s.archiveOwnerRevision++
	return nil
}

func (s *Service) syncer(job jobfiles.Job) (Syncer, error) {
	sy, ok := s.syncers[job.Kind]
	if !ok {
		return nil, fmt.Errorf("job %s is a %q job and Gormlin has no owner for that kind", job.ID, job.Kind)
	}
	return sy, nil
}

// find returns the job and whether it is in the archive.
func (s *Service) find(id string) (jobfiles.Job, bool, error) {
	return s.jobs.ReadRetained(id)
}

// Archive moves an active job out of the active view.
func (s *Service) Archive(id, by string) error {
	return s.place(id, by, true, false, nil)
}

// ArchiveIf is Archive for a caller that decided from an earlier look (the storage sweep): still is run on the job as it
// is under the placement lock, immediately before the move, so a restore or a write after that look wins
// (ErrNoLongerEligible, nothing moved). still must only read.
func (s *Service) ArchiveIf(id, by string, still func(jobfiles.Job) error) error {
	if still == nil {
		return fmt.Errorf("archive of job %s needs an eligibility rule", id)
	}
	return s.place(id, by, true, false, still)
}

// FinishArchive repeats the Archive of a job that is already in the archive, to finish what an earlier attempt left
// (its owner's drop of its copy). Under the placement lock it refuses a job that is not archived right now with
// jobfiles.ErrNotArchived, so a job a person restored in the meantime is never moved back.
func (s *Service) FinishArchive(id, by string) error {
	return s.place(id, by, true, true, nil)
}

// Unarchive returns an archived job to the active view.
func (s *Service) Unarchive(id, by string) error {
	return s.place(id, by, false, false, nil)
}

// MaxArchivedShown bounds one Archived view read; Total says how many exist.
const MaxArchivedShown = 500

// ArchivedPage is the Archived view: the newest archived jobs and the total.
type ArchivedPage = seam.ArchivedJobList

// ListArchived reads jobs/archive/ on demand, newest first, at most
// MaxArchivedShown rows.
func (s *Service) ListArchived() (ArchivedPage, error) {
	jobs, err := s.jobs.ListArchived("")
	if err != nil {
		return ArchivedPage{}, err
	}
	s.mu.Lock()
	owners := make(map[string]Syncer, len(s.syncers))
	releaseOwners := s.holdSnapshotKindsLocked()
	defer releaseOwners()
	for kind, owner := range s.syncers {
		if r := s.ownedKinds[kind]; r != nil && (r.closing || r.closingIntent.Load()) {
			continue
		}
		owners[kind] = owner
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out := make([]ArchivedJob, 0, min(len(jobs), MaxArchivedShown))
	for i := len(jobs) - 1; i >= 0 && len(out) < MaxArchivedShown; i-- {
		j := jobs[i]
		row := ArchivedJob{ID: j.ID, Kind: j.Kind, Title: j.Title, State: j.State, Cause: j.Cause,
			CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt, OwnerConversationID: j.Owner.ConversationID}
		if reviewer, ok := owners[j.Kind].(ArchivedDeliveryReviewer); ok {
			review, reviewErr := reviewer.ArchivedJobDeliveryReview(ctx, j)
			if reviewErr != nil {
				review = "Result delivery could not be verified. Inspect the parent conversation before sending it again."
				if j.Kind == "child" {
					row.OwnerConversationID = ""
				}
			}
			row.DeliveryReview = review
		} else if j.Kind == "child" {
			row.DeliveryReview = "Child result delivery could not be verified. Inspect the parent conversation before sending it again."
			row.OwnerConversationID = ""
		}
		out = append(out, row)
	}
	orphans, total, err := s.jobs.ListOrphanSidecars(MaxArchivedShown)
	if err != nil {
		return ArchivedPage{}, err
	}
	retained := make([]seam.OrphanJobSidecars, 0, len(orphans))
	for _, orphan := range orphans {
		retained = append(retained, seam.OrphanJobSidecars{ID: orphan.ID, Paths: orphan.Paths})
	}
	return ArchivedPage{Jobs: out, Total: len(jobs), OrphanSidecars: retained, OrphanTotal: total}, nil
}

// logLater queues an INFO line written while the lifecycle lock is held; unlockAndLog writes it after the
// lock is released, so a log handler can never wait on this service.
func (s *Service) logLater(msg string, args ...any) {
	s.later = append(s.later, func() { s.log.Info(msg, args...) })
}

func (s *Service) unlockAndLog() {
	later := s.later
	s.later = nil
	s.mu.Unlock()
	for _, write := range later {
		write()
	}
}

// actionName drops the actor from an owner-use key ("action\x00by").
func actionName(key string) string {
	name, _, _ := strings.Cut(key, "\x00")
	return name
}

func (s *Service) done(action string, job jobfiles.Job, by string) {
	s.log.Info("job lifecycle action", "module", "jobs", "receipt", true, "action", action, "job_id", job.ID, "kind", job.Kind, "title", job.Title, "by", by)
}

func (s *Service) fail(action, id, by string, err error) error {
	// The refusal is returned to the caller, who shows it; it is not a host fault, so it does not count as a warning.
	s.log.Info("job lifecycle action refused", "module", "jobs", "receipt", true, "action", action, "job_id", id, "by", by, "cause", err.Error())
	return err
}

// Placement errors may still have moved files. Reconcile the actual envelope,
// outside jobfiles' lock, and preserve both the filesystem and owner failures.
func (s *Service) reconcilePlacement(id string, sy Syncer) (func(), error) {
	job, archived, err := s.find(id)
	if err != nil {
		return nil, err
	}
	if archived {
		if drop, ok := sy.(deferredDropSyncer); ok {
			return drop.JobDroppedDeferred(id, false)
		}
		return nil, sy.JobDropped(id, false)
	}
	return restoreJob(sy, job)
}
