package goals

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// goalCache is the process's in-memory copy of the goal files, so a read of "every goal" (the send path's goal
// capture, control events and related-goal read; the check-in and recovery loops) lists and decodes nothing from
// the jobs store. It holds each goal's file envelope as last written or read: a few KB per goal now that the
// history is in the sidecar. It is built once by one jobs listing, then follows this store's own writes (save puts
// the file it wrote). This process is the only writer of its goal files, so that is the whole truth, with one
// exception: a goal job that is archived or deleted through the jobs lifecycle. Those changes arrive as a
// change notification this store did not cause (jobfiles ObserveChanges), and drop the cache; the next read
// builds it again. Readers never wait for a goal write: they take c.mu for a map copy only.
type goalCache struct {
	mu    sync.Mutex
	jobs  map[string]jobfiles.Job // nil until built, and after a change this store did not make
	gen   uint64                  // bumped by every put and drop, so a build that raced one is retried
	build sync.Mutex              // one build at a time
	// writing counts this store's own goal saves in flight; the change notification of such a write is not foreign.
	writing atomic.Int32
}

func (c *goalCache) put(job jobfiles.Job) {
	c.mu.Lock()
	if c.jobs != nil {
		c.jobs[job.ID] = job
	}
	c.gen++
	c.mu.Unlock()
}

// foreign is the change notification of a job file write, move or delete: kind is "" when unknown.
func (c *goalCache) foreign(kind string) (dropped bool) {
	if (kind != KindGoal && kind != "") || c.writing.Load() > 0 {
		return false
	}
	c.mu.Lock()
	dropped = c.jobs != nil
	c.jobs = nil
	c.gen++
	c.mu.Unlock()
	return dropped
}

// goalJobs returns every goal file envelope with its body, from memory once built.
func (s *Store) goalJobs() ([]jobfiles.Job, error) {
	c := &s.cache
	for attempt := 0; ; attempt++ {
		c.mu.Lock()
		if c.jobs != nil {
			out := make([]jobfiles.Job, 0, len(c.jobs))
			for _, job := range c.jobs {
				out = append(out, job)
			}
			c.mu.Unlock()
			return out, nil
		}
		gen := c.gen
		c.mu.Unlock()
		c.build.Lock()
		jobs, err := s.jobs()
		if err != nil {
			c.build.Unlock()
			return nil, err
		}
		started := time.Now()
		source := "sidecars"
		list, err := s.fastGoalJobs(jobs)
		if err != nil {
			s.log.Warn("goal list without the jobs index failed; asking the index", "module", "goals", "cause", err.Error(), "effect", "this read waits for the jobs index")
			source = "index"
			if list, err = jobs.List(KindGoal); err != nil {
				c.build.Unlock()
				return nil, err
			}
		}
		c.mu.Lock()
		if c.gen == gen || attempt >= 2 {
			if c.gen == gen {
				c.jobs = make(map[string]jobfiles.Job, len(list))
				bytes := 0
				for _, job := range list {
					c.jobs[job.ID] = job
					bytes += len(job.Body)
				}
				s.logEvent("goal cache built", "goals", len(list), "bytes", bytes, "elapsed_ms", time.Since(started).Milliseconds(), "source", source)
				if source == "sidecars" {
					go s.verifyGoalList(jobs, len(list))
				}
			}
			c.mu.Unlock()
			c.build.Unlock()
			return list, nil
		}
		c.mu.Unlock()
		c.build.Unlock()
	}
}

// observeGoalChanges drops the cache when a goal job changes behind this store's back.
func (s *Store) observeGoalChanges() {
	if s.homes == nil || s.homes.Jobs == nil {
		return
	}
	s.homes.Jobs.ObserveChanges(func(kind string) {
		if s.cache.foreign(kind) {
			s.logEvent("goal cache dropped", "cause", "a goal job was changed, archived or deleted outside this store", "kind", kind,
				"effect", "the next read of the goals lists them again")
		}
	})
}
