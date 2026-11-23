package storagesweep

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type fakeSettings struct {
	mu sync.Mutex
	s  seam.StorageSettings
	// gate, when set, holds ReadStorageSettings until it is closed, so a test can keep a pass running.
	gate    chan struct{}
	entered chan struct{}
}

func (f *fakeSettings) set(s seam.StorageSettings) { f.mu.Lock(); f.s = s; f.mu.Unlock() }
func (f *fakeSettings) ReadStorageSettings(context.Context) (seam.StorageSettings, error) {
	if f.entered != nil {
		select {
		case f.entered <- struct{}{}:
		default:
		}
	}
	if f.gate != nil {
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.s, nil
}

// failingLifecycle is the real joblifecycle.Service with two seams a test can use: ids it refuses, and a
// function that runs right before a delete is handed to the service (the moment a person could act).
type failingLifecycle struct {
	*joblifecycle.Service
	mu           sync.Mutex
	fail         map[string]error
	beforeDelete func(id string)
	log          []string
}

func (f *failingLifecycle) Archive(id, by string) error {
	f.mu.Lock()
	err := f.fail[id]
	f.log = append(f.log, "archive "+id)
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.Service.Archive(id, by)
}

func (f *failingLifecycle) DeleteArchived(ctx context.Context, id, by string, before time.Time) error {
	f.mu.Lock()
	err := f.fail["delete "+id]
	f.log = append(f.log, "delete "+id)
	hook := f.beforeDelete
	f.mu.Unlock()
	if err != nil {
		return err
	}
	if hook != nil {
		hook(id)
	}
	return f.Service.DeleteArchived(ctx, id, by, before)
}

// flakyOwner is a kind owner that cannot drop its copy of an archived job while fails is above zero.
type flakyOwner struct {
	joblifecycle.Uncached
	fails int
}

func (f *flakyOwner) JobDropped(string, bool) error {
	if f.fails > 0 {
		f.fails--
		return errors.New("the owner is busy")
	}
	return nil
}

// fakeChildren answers the delivery review: the words for an id in owed, empty for the rest.
type fakeChildren struct{ owed map[string]string }

func (f *fakeChildren) ArchivedJobDeliveryReview(_ context.Context, job jobfiles.Job) (string, error) {
	return f.owed[job.ID], nil
}

// fakeTranscripts stands in for the conversation store; the store's own archive is tested in package conversation.
type fakeTranscripts struct {
	candidates []conversation.ArchiveCandidate
	results    map[seam.OpaqueID]error
	archived   []seam.OpaqueID
	idleBefore time.Time
	passedIdle time.Time
	stored     []conversation.ArchivedTranscript
	deleteErr  map[seam.OpaqueID]error
	deleted    []seam.OpaqueID
	deleteCut  time.Time
}

func (f *fakeTranscripts) ArchiveCandidates(_ context.Context, idleBefore time.Time) ([]conversation.ArchiveCandidate, error) {
	f.idleBefore = idleBefore
	return f.candidates, nil
}

func (f *fakeTranscripts) ArchiveForStorageSweep(_ context.Context, id seam.OpaqueID, idleBefore time.Time) (conversation.StorageArchiveResult, error) {
	f.passedIdle = idleBefore
	if err := f.results[id]; err != nil {
		return conversation.StorageArchiveResult{}, err
	}
	f.archived = append(f.archived, id)
	return conversation.StorageArchiveResult{OriginalBytes: 1000, CompressedBytes: 100}, nil
}

func (f *fakeTranscripts) ArchivedTranscripts(context.Context) ([]conversation.ArchivedTranscript, error) {
	return f.stored, nil
}

func (f *fakeTranscripts) DeleteArchivedForStorageSweep(_ context.Context, id seam.OpaqueID, before time.Time) error {
	f.deleteCut = before
	if err := f.deleteErr[id]; err != nil {
		return err
	}
	f.deleted = append(f.deleted, id)
	return nil
}

// committed is the parent-transcript proof an earlier run's enrolled wake is checked against.
type committed struct {
	mu   sync.Mutex
	done bool
	err  error
}

func (c *committed) set(done bool, err error) { c.mu.Lock(); c.done, c.err = done, err; c.mu.Unlock() }
func (c *committed) check(context.Context, seam.OpaqueID, string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.done, c.err
}
