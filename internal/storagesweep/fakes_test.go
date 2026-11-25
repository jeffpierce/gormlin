package storagesweep

import (
	"context"
	"errors"
	"strings"
	"sync"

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

// failingLifecycle is the real joblifecycle.Service with a seam a test can use: ids it refuses.
type failingLifecycle struct {
	*joblifecycle.Service
	mu   sync.Mutex
	fail map[string]error
	log  []string
	// beforeFinish runs right before FinishArchive is handed to the service (the moment a person could restore the job).
	beforeFinish func(id string)
}

func (f *failingLifecycle) ArchiveIf(id, by string, still func(jobfiles.Job) error) error {
	f.mu.Lock()
	err := f.fail[id]
	f.log = append(f.log, "archive "+id)
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.Service.ArchiveIf(id, by, still)
}

func (f *failingLifecycle) DeleteFinished(ctx context.Context, id, by string) error {
	f.mu.Lock()
	err := f.fail[id]
	f.log = append(f.log, "delete "+id)
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.Service.DeleteFinished(ctx, id, by)
}

func (f *failingLifecycle) FinishArchive(id, by string, rule func(jobfiles.Job) error) error {
	f.mu.Lock()
	f.log = append(f.log, "finish "+id)
	hook := f.beforeFinish
	f.mu.Unlock()
	if hook != nil {
		hook(id)
	}
	return f.Service.FinishArchive(id, by, rule)
}

func (f *failingLifecycle) calls(prefix string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, entry := range f.log {
		if strings.HasPrefix(entry, prefix) {
			n++
		}
	}
	return n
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
