package jobcontrol

import (
	"context"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// workdirFences is the set of folders no new command may start in. A fence is
// held only while a caller is deleting that exact folder, so it never delays a
// command anywhere else.
type workdirFences struct {
	mu    sync.Mutex
	next  uint64
	paths map[uint64]string
}

func (f *workdirFences) add(path string) uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.paths == nil {
		f.paths = map[uint64]string{}
	}
	f.next++
	f.paths[f.next] = path
	return f.next
}

func (f *workdirFences) remove(id uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.paths, id)
}

func (f *workdirFences) covering(workdir string) (string, bool) {
	if workdir == "" {
		return "", false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, path := range f.paths {
		if gitworktree.PathWithin(path, workdir) {
			return path, true
		}
	}
	return "", false
}

// admitUnderFence is called by Start while it holds admitMu shared, so a start
// either sees the fence or finishes its admission before FenceCommandWorkdir
// returns its snapshot.
func (a *Authority) admitUnderFence(workdir string) error {
	path, fenced := a.fences.covering(workdir)
	if !fenced {
		return nil
	}
	a.Logger.Info("command start refused inside a folder being removed", "receipt", true, "working_directory", workdir,
		"fenced_path", path, "cause", "workdir_fenced_for_removal")
	return problem(seam.CodeJobDenied, "the working directory is being removed by the startup worktree cleanup; retry once it is gone or choose another directory")
}

// FenceCommandWorkdir stops new commands from starting inside path and returns
// the command jobs the host owns after every start already in flight has been
// admitted. The caller must call release when it no longer deletes path. The
// wait is bounded by one durable admission; nothing outside path is delayed.
func (a *Authority) FenceCommandWorkdir(ctx context.Context, path string) (seam.CommandJobActivitySnapshot, func(), error) {
	if strings.TrimSpace(path) == "" {
		return seam.CommandJobActivitySnapshot{}, func() {}, problem(seam.CodeJobInvalid, "a worktree fence needs a path")
	}
	id := a.fences.add(path)
	release := func() { a.fences.remove(id) }
	a.admitMu.Lock()
	//lint:ignore SA2001 the empty critical section is the barrier: it waits for starts that passed the fence check before it was added
	a.admitMu.Unlock()
	snapshot, err := a.ReadActiveCommandJobs(ctx)
	if err != nil {
		release()
		return seam.CommandJobActivitySnapshot{}, func() {}, err
	}
	return snapshot, release, nil
}

var _ seam.CommandJobWorkdirFence = (*Authority)(nil)
