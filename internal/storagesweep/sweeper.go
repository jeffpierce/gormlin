// Package storagesweep is the background cleanup that keeps old finished work out of the hot
// directories (gormlin:166, ruling gormlin:168 option C). It decides what is old enough and
// safe to touch, then calls the code that already archives and deletes: joblifecycle's Archive
// and Delete move a job's envelope and sidecars into jobs/archive/ by rename (nothing is
// compressed), and the conversation store's ArchiveForStorageSweep gzips an idle transcript.
// This package never moves, compresses or removes a job or transcript itself.
package storagesweep

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// By is the actor the sweep's archive and delete calls carry into the lifecycle log lines.
const By = conversation.StorageSweepActor

// Jobs is the jobs home as the sweep reads it.
type Jobs interface {
	ListEnvelopes(kind string) ([]jobfiles.Job, error) // hot jobs, no bodies
	Read(id string) (jobfiles.Job, error)              // one hot job with its body
	ReadRetained(id string) (jobfiles.Job, bool, error)
}

// Files is the data root: the archive listing, the sweep's own small ledger, and the byte counts.
type Files interface {
	Root() string
	List(relDir, ext string) ([]string, error)
	ReadJSON(rel string, v any) error
	WriteJSON(rel string, v any) error
}

// Lifecycle is joblifecycle.Service: the one authority that archives and deletes a job.
type Lifecycle interface {
	Archive(id, by string) error
	Delete(id, by string) error
}

// Results is the command job result queue (jobs.Store). It answers which results still wait to be delivered.
type Results interface {
	QueuedJobResults(ctx context.Context, limit int) ([]seam.JobResultOutboxRecord, error)
}

// ChildResults is the conversation store's reading of a child assignment's own delivery evidence: empty means every
// result it produced reached its parent; any words mean one is still owed or cannot be shown to have arrived.
type ChildResults interface {
	ArchivedJobDeliveryReview(ctx context.Context, job jobfiles.Job) (string, error)
}

// Transcripts is the conversation store's archive for the storage sweep.
type Transcripts interface {
	ArchiveCandidates(ctx context.Context, idleBefore time.Time) ([]conversation.ArchiveCandidate, error)
	ArchiveForStorageSweep(ctx context.Context, id seam.OpaqueID) (conversation.StorageArchiveResult, error)
}

// Config composes a Sweeper. Context bounds every pass (a pass never runs on a request's context).
type Config struct {
	Context     context.Context
	Jobs        Jobs
	Files       Files
	Lifecycle   Lifecycle
	Results     Results
	Children    ChildResults
	Transcripts Transcripts
	Settings    seam.StorageSettingsReader
	Log         *slog.Logger
	Now         func() time.Time
	// Pause is how long a pass rests after each job it moves or removes, so the lifecycle lock is
	// free for the person's own actions between items. FirstDelay and Every schedule Run.
	Pause, FirstDelay, Every time.Duration
}

// Sweeper implements seam.StorageSweeper and runs the scheduled passes.
type Sweeper struct {
	cfg Config

	mu     sync.Mutex
	flight *flight

	causes map[string]string // last failure cause per item, so a repeat refusal is not a new WARN every pass
}

type flight struct {
	done  chan struct{}
	reply seam.StorageSweepReply
	err   error
}

var _ seam.StorageSweeper = (*Sweeper)(nil)

// New checks the composition and returns the sweeper. Nothing runs until Run or SweepNow.
func New(cfg Config) (*Sweeper, error) {
	switch {
	case cfg.Jobs == nil, cfg.Files == nil, cfg.Lifecycle == nil, cfg.Results == nil, cfg.Children == nil, cfg.Transcripts == nil, cfg.Settings == nil:
		return nil, fmt.Errorf("storage sweep needs the jobs home, data root, job lifecycle, result queues, transcripts and settings")
	}
	if cfg.Context == nil {
		cfg.Context = context.Background()
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.FirstDelay <= 0 {
		cfg.FirstDelay = 3 * time.Minute
	}
	if cfg.Every <= 0 {
		cfg.Every = time.Hour
	}
	return &Sweeper{cfg: cfg, causes: map[string]string{}}, nil
}

// Run does the scheduled passes: the first a few minutes after start, then every hour, until ctx ends.
func (s *Sweeper) Run(ctx context.Context) {
	s.cfg.Log.Info("storage sweep scheduled", "module", "storage", "first_in_ms", s.cfg.FirstDelay.Milliseconds(), "every_ms", s.cfg.Every.Milliseconds())
	timer := time.NewTimer(s.cfg.FirstDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			s.waitForPass() // a pass in flight stops at its next item; the window waits for it so no store is closed under it
			return
		case <-timer.C:
			if _, err := s.sweep(ctx, "scheduled"); err != nil && ctx.Err() == nil {
				s.cfg.Log.Warn("storage sweep failed", "module", "storage", "trigger", "scheduled", "cause", err.Error(), "effect", "the next scheduled pass tries again")
			}
			timer.Reset(s.cfg.Every)
		}
	}
}

// SweepNow is the Admin "Run now" button. A pass already running is joined, never doubled.
func (s *Sweeper) SweepNow(ctx context.Context) (seam.StorageSweepReply, error) {
	return s.sweep(ctx, "run_now")
}

// sweep starts a pass on the sweeper's own context (or joins the one running) and waits for it. Only
// the wait honours ctx: a request that gives up does not cut the pass off halfway.
func (s *Sweeper) sweep(ctx context.Context, trigger string) (seam.StorageSweepReply, error) {
	s.mu.Lock()
	f := s.flight
	if f == nil {
		f = &flight{done: make(chan struct{})}
		s.flight = f
		go s.runPass(f, trigger)
	} else {
		s.cfg.Log.Info("storage sweep joined the pass already running", "module", "storage", "trigger", trigger)
	}
	s.mu.Unlock()
	select {
	case <-f.done:
		return f.reply, f.err
	case <-ctx.Done():
		return seam.StorageSweepReply{}, ctx.Err()
	}
}

func (s *Sweeper) runPass(f *flight, trigger string) {
	defer func() {
		if r := recover(); r != nil {
			f.err = fmt.Errorf("storage sweep stopped by an internal error: %v", r)
			s.cfg.Log.Error("storage sweep panicked", "module", "storage", "trigger", trigger, "cause", fmt.Sprint(r))
		}
		s.mu.Lock()
		s.flight = nil
		s.mu.Unlock()
		close(f.done)
	}()
	f.reply, f.err = s.pass(s.cfg.Context, trigger)
}

// waitForPass blocks until the pass in flight, if any, has returned.
func (s *Sweeper) waitForPass() {
	s.mu.Lock()
	f := s.flight
	s.mu.Unlock()
	if f != nil {
		<-f.done
	}
}
