//go:build palacescale

package palace_test

// scale_session: one measured Palace, opened on a fresh copy of a seed and
// composed the way cmd/gormlin composes it (Store, IndexService with
// automatic embedding, AuthorityProjection, RecallService, BootstrapService,
// palacecontext over NewStoreWhiff, and the surfaces of
// scale_surfaces_palacescale_test.go: crosslink, graph context, maintenance,
// similarity with its write hook, citations), plus the per-sample measurement: wall
// time, the Store-lock probe, process I/O bytes and Go heap allocation.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/palacecontext"
)

type scaleSession struct {
	dir       string
	store     *palace.Store
	index     *palace.IndexService
	recall    *palace.RecallService
	boot      *palace.BootstrapService
	turn      *palacecontext.Service
	surf      *scaleSurfaces
	watch     *scaleWatch
	workspace string
	emb       *scaleEmbedder
	log       *slog.Logger
}

func scaleLogger(out io.Writer, watch *scaleWatch) *slog.Logger {
	return slog.New(scaleHandler{inner: slog.NewJSONHandler(out, &slog.HandlerOptions{Level: slog.LevelInfo}), watch: watch})
}

func openScaleSession(cfg scaleConfig, emb *scaleEmbedder, seed scaleSeed, name string, logOut io.Writer) (*scaleSession, error) {
	return openScaleSessionWith(cfg, emb, seed, name, logOut, false)
}

// openScaleSessionWith with deferBoot builds the index service the way the
// windowed app does before its first window is published
// (NewIndexServiceDeferred, window_normal_start.go): automatic embedding is
// attached but the boot recovery scan, which loads every database, has not run.
func openScaleSessionWith(cfg scaleConfig, emb *scaleEmbedder, seed scaleSeed, name string, logOut io.Writer, deferBoot bool) (*scaleSession, error) {
	dir, err := copyScaleSeed(seed.Dir, cfg.workRoot, name, true)
	if err != nil {
		return nil, err
	}
	watch := &scaleWatch{}
	s := &scaleSession{dir: dir, watch: watch, emb: emb, log: scaleLogger(logOut, watch)}
	if err := s.open(deferBoot); err != nil {
		return nil, err
	}
	s.waitIdle(cfg.waitTimeout)
	return s, nil
}

// open opens the Store on s.dir and composes every service over it.
func (s *scaleSession) open(deferBoot bool) error {
	ctx := context.Background()
	store, err := palace.Open(ctx, s.dir, scalePersonal, s.log)
	if err != nil {
		return err
	}
	store.ConfigureEmbedding(s.emb.config())
	newIndex := palace.NewIndexService
	if deferBoot {
		newIndex = palace.NewIndexServiceDeferred
	}
	index := newIndex(ctx, store)
	authority := palace.NewAuthorityProjection(store, s.log)
	recall := palace.NewRecallService(store, palace.NewStoreRecallEmbedder(store), authority, authority, s.log)
	boot := palace.NewBootstrapService(store, store, s.log)
	turn := palacecontext.New(boot, palacecontext.NewStoreWhiff(store, recall, s.log), s.log)
	surf := composeScaleSurfaces(store, authority, s.log)
	workspace := filepath.Join(s.dir, "workspace") // no .palace.toon: the agent profile routes the turn
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		return errors.Join(err, index.Close(), store.Close())
	}
	s.store, s.index, s.recall, s.boot, s.turn, s.surf, s.workspace = store, index, recall, boot, turn, surf, workspace
	return nil
}

// reopen is an app restart on the same files: Close (which saves the
// similarity projection), then open and compose again. It returns how long
// Close took.
func (s *scaleSession) reopen(cfg scaleConfig) (float64, error) {
	started := time.Now()
	err := errors.Join(s.index.Close(), s.store.Close())
	closeMS := msSince(started)
	if err != nil {
		return closeMS, err
	}
	if err := s.open(false); err != nil {
		return closeMS, err
	}
	s.waitIdle(cfg.waitTimeout)
	return closeMS, nil
}

func (s *scaleSession) close() error {
	err := errors.Join(s.index.Close(), s.store.Close())
	return errors.Join(err, os.RemoveAll(s.dir))
}

// waitIdle waits until no embedding worker or index run is active and the
// Store lock is free on three polls in a row: runAuto's last queue check runs
// after it leaves the active set, under the Store lock.
func (s *scaleSession) waitIdle(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for quiet := 0; quiet < 3; {
		if time.Now().After(deadline) {
			return false
		}
		if palace.ScaleIndexIdle(s.index) && palace.ScaleLockWait(s.store) < 2*time.Millisecond {
			quiet++
		} else {
			quiet = 0
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}

// scaleSample is one measured repetition. MS is the operation's primary time;
// Extra holds its secondary times and counts. Lock* come from the probe: the
// longest single wait and the summed waits of a goroutine taking the Store
// lock exclusively every ~0.25 ms during the sample (a lower bound on how
// long the operation held s.mu, and exactly what any concurrent writer, recall
// or whiff would have waited). I/O bytes are the process counters' delta,
// AllocBytes the Go heap allocated during the sample, GCs the collections
// that ran, PeakWS the process's peak working set so far.
type scaleSample struct {
	MS           float64            `json:"ms"`
	Extra        map[string]float64 `json:"extra,omitempty"`
	Error        string             `json:"error,omitempty"`
	LockMeasured bool               `json:"lock_measured"`
	LockMaxMS    float64            `json:"lock_max_wait_ms"`
	LockSumMS    float64            `json:"lock_blocked_ms"`
	ReadBytes    uint64             `json:"read_bytes"`
	WriteBytes   uint64             `json:"write_bytes"`
	AllocBytes   uint64             `json:"alloc_bytes"`
	GCs          uint32             `json:"gcs"`
	PeakWS       uint64             `json:"peak_working_set_bytes"`
	IOMeasured   bool               `json:"io_measured"`
}

// scaleMeasure runs one repetition. run returns its primary time in ms (0 =
// the whole call) and extras; an error is kept on the sample, not fatal.
func scaleMeasure(store *palace.Store, run func() (float64, map[string]float64, error)) scaleSample {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	io0, ok0 := scaleProcessIO()
	probe := startScaleProbe(store)
	started := time.Now()
	ms, extra, err := run()
	whole := msSince(started)
	maxWait, sumWait := probe.stop()
	io1, ok1 := scaleProcessIO()
	runtime.ReadMemStats(&after)
	if ms == 0 {
		ms = whole
	}
	sample := scaleSample{MS: ms, Extra: extra, LockMeasured: store != nil, LockMaxMS: ms64(maxWait), LockSumMS: ms64(sumWait),
		AllocBytes: after.TotalAlloc - before.TotalAlloc, GCs: after.NumGC - before.NumGC, PeakWS: scalePeakWorkingSet(), IOMeasured: ok0 && ok1}
	if sample.IOMeasured {
		sample.ReadBytes, sample.WriteBytes = io1.read-io0.read, io1.written-io0.written
	}
	if err != nil {
		sample.Error = err.Error()
	}
	return sample
}

type scaleProbe struct {
	quit, done chan struct{}
	max, sum   time.Duration
}

func startScaleProbe(store *palace.Store) *scaleProbe {
	p := &scaleProbe{quit: make(chan struct{}), done: make(chan struct{})}
	if store == nil {
		close(p.done)
		return p
	}
	go func() {
		defer close(p.done)
		for {
			select {
			case <-p.quit:
				return
			default:
			}
			if waited := palace.ScaleLockWait(store); waited > 200*time.Microsecond {
				p.sum += waited
				p.max = max(p.max, waited)
			}
			time.Sleep(250 * time.Microsecond)
		}
	}()
	return p
}

func (p *scaleProbe) stop() (time.Duration, time.Duration) {
	close(p.quit)
	<-p.done
	return p.max, p.sum
}

func ms64(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
