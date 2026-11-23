package jobfiles

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// The active-folder index is built once, on the first listing, from every
// jobs/*.json. On a large data root that is thousands of files and hundreds of
// megabytes, so the build reads them with a bounded pool of workers and holds
// Store.mu only for the final swap. While it runs, every other operation
// (Read, Write, a control action's envelope write) proceeds against the files
// directly; writes that land meanwhile are recorded in the build's overlay and
// applied at the swap.

// indexBuild is the one cold build of the index in flight.
type indexBuild struct {
	done    chan struct{}
	overlay map[string]*Job // id -> job written during the build; nil = removed
	invalid string          // set when an uncertain write dropped the index mid-build
	cause   string          // why the index is being read again (empty on the first build)
	trigger string          // who asked for this build: boot_background, first_list, active_set_rebuild, rebuild_after_drop
	caller  string          // for first_list and rebuild_after_drop: the first function outside this package on the stack
	err     error           // set when the build could not list or read the folder
}

const maxIndexWorkers = 8

func indexWorkerCount(files int) int {
	workers := runtime.NumCPU()
	if workers < 2 {
		workers = 2
	}
	if workers > maxIndexWorkers {
		workers = maxIndexWorkers
	}
	if workers > files {
		workers = files
	}
	return workers
}

// awaitActiveLocked returns with mu held and s.active built. It releases mu
// while the index is read from disk (by this caller, or by another caller it
// waits for), so the caller must not assume state it read before the call.
func (s *Store) awaitActiveLocked() error {
	for s.active == nil {
		if b := s.build; b != nil {
			s.mu.Unlock()
			<-b.done
			s.mu.Lock()
			if b.err != nil {
				return b.err
			}
			continue
		}
		b := &indexBuild{done: make(chan struct{}), overlay: map[string]*Job{}, cause: s.indexDropCause, trigger: s.indexTrigger}
		if b.trigger == "" {
			b.trigger = "first_list"
			if b.cause != "" {
				b.trigger = "rebuild_after_drop"
			}
			b.caller = callerOutsideJobfiles()
		}
		s.indexDropCause, s.indexTrigger = "", ""
		s.build = b
		s.mu.Unlock()
		err := s.runBuild(b)
		s.mu.Lock()
		if err != nil {
			return err
		}
	}
	return nil
}

// runBuild reads the folder without mu, swaps the result in under mu, and
// returns with mu released.
func (s *Store) runBuild(b *indexBuild) (err error) {
	started := time.Now()
	swapped := false
	defer func() {
		if !swapped { // an error or panic before the swap: let waiters go
			s.mu.Lock()
			s.build, b.err = nil, err
			close(b.done)
			s.mu.Unlock()
		}
	}()
	built, err := s.readActiveFolder()
	if err != nil {
		s.log.Error("jobs index build failed", "module", "jobs", "error", err.Error(), "effect", "listings fail until the folder can be read")
		return err
	}
	s.mu.Lock()
	swapped = true
	lockStart := time.Now()
	s.build = nil
	if b.invalid != "" {
		close(b.done)
		s.mu.Unlock()
		s.log.Info("jobs index build discarded", "module", "jobs", "files", built.files, "cause", b.invalid, "effect", "index is read again by the next caller")
		return nil
	}
	for id, job := range b.overlay {
		if job == nil {
			delete(built.index, id)
		} else {
			built.index[id] = *job
		}
	}
	s.active = built.index
	activeSetLog := s.asetAdoptLocked(built.index, built.bytes, started)
	held := time.Since(lockStart)
	close(b.done)
	s.mu.Unlock()
	unreadable := 0
	for _, failure := range built.failures {
		if _, overlaid := b.overlay[strings.TrimSuffix(failure.name, ".json")]; overlaid {
			continue // written or removed while the build ran; the overlay is the truth
		}
		unreadable++
		s.log.Error("job file unreadable", "module", "jobs", "file", Folder+"/"+failure.name, "error", failure.err.Error(), "effect", "job skipped; it will not appear in Jobs")
	}
	s.log.Info("jobs index built", "module", "jobs", "files", built.files, "bytes", built.bytes, "workers", built.workers,
		"unreadable", unreadable, "overlaid", len(b.overlay), "rebuild_cause", b.cause, "trigger", b.trigger, "caller", b.caller,
		"elapsed_ms", time.Since(started).Milliseconds(), "lock_held_ms", held.Milliseconds(), "lock_held_us", held.Microseconds())
	if activeSetLog != nil {
		activeSetLog()
	}
	return nil
}

type builtIndex struct {
	index    map[string]Job
	failures []indexReadFailure
	files    int
	bytes    int64
	workers  int
}

type indexReadFailure struct {
	name string
	err  error
}

// readActiveFolder reads every jobs/*.json with a bounded pool of workers. It
// takes no lock: a file replaced meanwhile is read whole (writes are atomic
// renames) and the build's overlay supersedes it at the swap.
func (s *Store) readActiveFolder() (builtIndex, error) {
	names, err := s.files.List(Folder, ".json")
	if err != nil {
		return builtIndex{}, err
	}
	if hook := s.indexReadHook; hook != nil {
		hook()
	}
	type slot struct {
		job  Job
		size int64
		err  error
	}
	slots := make([]slot, len(names))
	workers := indexWorkerCount(len(names))
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(names) {
					return
				}
				slots[i].job, slots[i].size, slots[i].err = s.readEnvelopeFile(Folder + "/" + names[i])
			}
		}()
	}
	wg.Wait()
	built := builtIndex{files: len(names), workers: workers}
	jobs := make([]Job, 0, len(names))
	for i, sl := range slots {
		built.bytes += sl.size
		if sl.err != nil {
			built.failures = append(built.failures, indexReadFailure{name: names[i], err: sl.err})
			continue
		}
		jobs = append(jobs, sl.job)
	}
	sortJobs(jobs)
	built.index = make(map[string]Job, len(jobs))
	for _, job := range jobs {
		built.index[job.ID] = job
	}
	return built, nil
}

// readEnvelopeFile is filestore.ReadJSON for a job file that also reports the
// file's size, with the same bound and error wording.
func (s *Store) readEnvelopeFile(rel string) (Job, int64, error) {
	abs, err := s.files.Path(rel)
	if err != nil {
		return Job{}, 0, err
	}
	file, err := os.Open(abs)
	if err != nil {
		return Job{}, 0, err
	}
	defer file.Close()
	var data bytes.Buffer
	if info, statErr := file.Stat(); statErr == nil && info.Size() < filestore.MaxFileBytes {
		data.Grow(int(info.Size()) + 1)
	}
	if _, err := data.ReadFrom(io.LimitReader(file, filestore.MaxFileBytes+1)); err != nil {
		return Job{}, int64(data.Len()), fmt.Errorf("read %s: %w", rel, err)
	}
	size := int64(data.Len())
	if size > filestore.MaxFileBytes {
		return Job{}, size, fmt.Errorf("%s is over the %d-byte file bound", rel, filestore.MaxFileBytes)
	}
	var job Job
	if err := json.Unmarshal(data.Bytes(), &job); err != nil {
		return Job{}, size, fmt.Errorf("decode %s: %w", rel, err)
	}
	return job, size, nil
}

// indexPutLocked records a committed envelope write. Before the index exists
// the write is kept in the running build's overlay (if any); with no build
// there is nothing to keep, the next build reads the file.
func (s *Store) indexPutLocked(job Job) {
	s.asetPutLocked(job)
	job = cloneJob(job)
	switch {
	case s.active != nil:
		s.active[job.ID] = job
	case s.build != nil:
		s.build.overlay[job.ID] = &job
	}
}

// indexRemoveLocked records that the envelope left the active folder.
func (s *Store) indexRemoveLocked(id string) {
	s.asetRemoveLocked(id)
	switch {
	case s.active != nil:
		delete(s.active, id)
	case s.build != nil:
		s.build.overlay[id] = nil
	}
}

// dropIndexLocked forgets the index because a write's outcome is unknown; a
// build running now is stale and is discarded at its swap. cause is logged.
func (s *Store) dropIndexLocked(cause string) {
	s.asetDropLocked(cause)
	s.active = nil
	s.indexDropCause = cause // logged by the next build; never log under mu (a log handler may list jobs)
	if s.build != nil && s.build.invalid == "" {
		s.build.invalid = cause
	}
}

// indexAfterMoveLocked settles the index after an archive or unarchive of id.
func (s *Store) indexAfterMoveLocked(id, to string, completed bool) {
	if !completed {
		s.dropIndexLocked("job move partially completed")
		return
	}
	if to == ArchiveFolder {
		s.indexRemoveLocked(id)
		return
	}
	var job Job
	if err := s.files.ReadJSON(Folder+"/"+id+".json", &job); err != nil {
		s.dropIndexLocked("unarchived job could not be read: " + err.Error())
		return
	}
	s.indexPutLocked(job)
}
