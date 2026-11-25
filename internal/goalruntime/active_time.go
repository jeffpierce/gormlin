package goalruntime

import (
	"errors"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A goal's elapsed-time budget counts active time (ruling gormlin:190): time
// the goal was active while this host ran. Paused, blocked, out-of-budget and
// stopped time, machine sleep, time the host was down and wall-clock changes
// are not counted. Each process measures the spans it sees on activeNanos and
// adds them to the goal's saved total, the sidecar jobs/goal/<id>.activetime.
// An open span ends at the last point this process banked it, so after a
// restart the previous process's span ends at its last recorded progress.

// activeTimeRecord is a goal's saved active time. RecordedAt is for people.
type activeTimeRecord struct {
	ActiveMS   int64         `json:"active_ms"`
	RecordedAt time.Time     `json:"recorded_at"`
	BootEpoch  seam.OpaqueID `json:"boot_epoch,omitempty"`
}

type activeTimeSidecars interface {
	ReadSidecar(id, ext string, v any) error
	WriteSidecar(id, ext string, v any) error
}

type activeGoal struct {
	loaded, found  bool  // the saved record was read; found: one existed
	loadErr        error // the saved record exists but could not be read
	savedMS        int64
	savedBoot      seam.OpaqueID
	gainedNS       int64 // active time this process added to savedMS
	open           bool  // seen active and not seen to stop
	openAt         int64 // activeNanos() when the open span was last banked
	dirty, writing bool
}

type activeClock struct {
	store    *goals.Store
	mu       sync.Mutex
	sidecars activeTimeSidecars
	goals    map[seam.OpaqueID]*activeGoal
	watching bool
	unsaved  sync.Once
}

// activeClocks holds one clock per goal store: the host's startup and normal
// goal runtimes share the store, so they share its clock.
var activeClocks sync.Map

func (r *Runtime) activeClock() *activeClock {
	if r == nil || r.store == nil {
		return nil
	}
	if c, ok := activeClocks.Load(r.store); ok {
		return c.(*activeClock)
	}
	c, _ := activeClocks.LoadOrStore(r.store, &activeClock{store: r.store, goals: map[seam.OpaqueID]*activeGoal{}})
	return c.(*activeClock)
}

// SetActiveTimeHome composes where goal active time is saved: the goals'
// own jobs home, as a declared sidecar that archives and deletes with the goal.
func (r *Runtime) SetActiveTimeHome(h *homes.Homes) {
	if c := r.activeClock(); c != nil && h != nil && h.Jobs != nil {
		c.mu.Lock()
		c.sidecars = h.Jobs
		c.mu.Unlock()
	}
}

func (c *activeClock) entryLocked(id seam.OpaqueID) *activeGoal {
	e := c.goals[id]
	if e == nil {
		e = &activeGoal{}
		c.goals[id] = e
	}
	return e
}

// observe records the goal seen in state. An active goal starts a span; with
// bank, an open span is added to the total (a turn boundary). A goal seen not
// active ends its span now: the command that changed it or the goal-write
// watcher sees that within moments of the change.
func (c *activeClock) observe(id seam.OpaqueID, state seam.GoalState, bank bool, by string) {
	if c == nil || id == "" {
		return
	}
	now := activeNanos()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.goals[id] == nil && state != seam.GoalActive {
		return // a goal list read of finished goals keeps nothing
	}
	e := c.entryLocked(id)
	switch {
	case state == seam.GoalActive && !e.open:
		e.open, e.openAt = true, now
		c.watchLocked()
		slog.Default().Debug("goal active time span started", "module", "goals", "goal_id", id, "by", by)
	case state == seam.GoalActive && bank:
		e.gainedNS += now - e.openAt
		e.openAt = now
		c.scheduleLocked(id, e)
	case state != seam.GoalActive && e.open:
		span := now - e.openAt
		e.gainedNS += span
		e.open = false
		c.scheduleLocked(id, e)
		slog.Default().Info("goal active time span ended", "module", "goals", "goal_id", id, "state", state, "by", by,
			"span_s", time.Duration(span).Seconds(), "active_s", time.Duration(e.gainedNS).Seconds()+float64(e.savedMS)/1000, "saved_total_read", e.loaded)
	}
}

// activeReading is a goal's active time now. Known is false for a goal with no
// saved record that this process never saw active: it predates active time.
type activeReading struct {
	ActiveMS  int64
	Known     bool
	Saved     bool
	SavedBoot seam.OpaqueID
	Open      bool
	Err       error
}

func (c *activeClock) reading(id seam.OpaqueID) activeReading {
	if c == nil {
		return activeReading{}
	}
	c.load(id)
	now := activeNanos()
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entryLocked(id)
	gained := e.gainedNS
	if e.open {
		gained += now - e.openAt
	}
	return activeReading{ActiveMS: e.savedMS + gained/int64(time.Millisecond), Known: e.found || e.open || e.gainedNS > 0,
		Saved: e.found, SavedBoot: e.savedBoot, Open: e.open, Err: e.loadErr}
}

// load reads the goal's saved record once. The read runs outside the clock's mutex.
func (c *activeClock) load(id seam.OpaqueID) {
	c.mu.Lock()
	e, sidecars := c.entryLocked(id), c.sidecars
	c.mu.Unlock()
	if e.loaded || sidecars == nil {
		return
	}
	var record activeTimeRecord
	err := sidecars.ReadSidecar(string(id), jobfiles.ActiveTimeExt, &record)
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case e.loaded:
	case err == nil:
		e.loaded, e.found, e.savedMS, e.savedBoot, e.loadErr = true, true, record.ActiveMS, record.BootEpoch, nil
	case errors.Is(err, os.ErrNotExist):
		e.loaded, e.loadErr = true, nil
	default:
		e.loadErr = err
		slog.Default().Warn("goal active time could not be read", "module", "goals", "goal_id", id, "cause", err.Error(),
			"effect", "its elapsed-time budget is not measured and its saved total is not overwritten; read again at the next boundary")
	}
}

func (c *activeClock) scheduleLocked(id seam.OpaqueID, e *activeGoal) {
	e.dirty = true
	if !e.writing {
		e.writing = true
		go c.persist(id)
	}
}

// persist saves the goal's total off the caller's path, so a pause or a turn
// boundary never waits on the jobs home. A total whose saved record could not
// be read is never written over it.
func (c *activeClock) persist(id seam.OpaqueID) {
	for {
		c.load(id)
		c.mu.Lock()
		e, sidecars := c.goals[id], c.sidecars
		if !e.dirty || sidecars == nil || !e.loaded {
			e.writing = false
			c.mu.Unlock()
			if sidecars == nil {
				c.unsaved.Do(func() {
					slog.Default().Warn("goal active time is not saved: no jobs home is composed", "module", "goals", "goal_id", id,
						"effect", "active time is counted in this process only")
				})
			}
			return
		}
		e.dirty = false
		record := activeTimeRecord{ActiveMS: e.savedMS + e.gainedNS/int64(time.Millisecond), RecordedAt: time.Now().UTC(), BootEpoch: c.store.BootEpoch()}
		c.mu.Unlock()
		if err := sidecars.WriteSidecar(string(id), jobfiles.ActiveTimeExt, record); err != nil {
			slog.Default().Warn("goal active time could not be saved", "module", "goals", "goal_id", id, "active_ms", record.ActiveMS,
				"cause", err.Error(), "effect", "kept in this process; saved again at the next change")
			c.mu.Lock()
			e.writing = false
			c.mu.Unlock()
			return
		}
	}
}
