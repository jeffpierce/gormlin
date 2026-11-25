package conversation

import (
	"context"
	"crypto/rand"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// rosterWalkKeep is how long a walk's inventory answers the walk's next page. The Board reads every page
	// back to back (boardWorkReads.ts), so a walk lasts seconds; a cursor kept longer reads the inventory again.
	rosterWalkKeep = 2 * time.Minute
	rosterWalkCap  = 16
	// rosterWalkSlow is when a whole walk's line is written at INFO instead of debug.
	rosterWalkSlow = time.Second
)

// rosterWalk is one reader's pass over every roster page: the retained inventory its first page read, which
// every later page of the same walk uses. Before this, each page re-read the whole inventory (every child
// job file under the jobs store lock), so the Board's read of ~12 pages scanned it ~12 times per refresh.
type rosterWalk struct {
	id        string
	origins   []childOriginRecord
	envelopes map[seam.OpaqueID]jobfiles.Job
	started   time.Time
	inventory time.Duration
	source    string // computed (first page) or walk_expired (a later page whose walk was no longer kept)
	pages     int
	rows      int
}

type rosterWalks struct {
	mu    sync.Mutex
	byID  map[string]*rosterWalk
	clock func() time.Time
}

// rosterWalkInventory returns the inventory for a page. A first page (walkID empty) reads it and starts a walk;
// a later page uses its walk's inventory, or reads it again when the walk is no longer kept.
func (s *Store) rosterWalkInventory(ctx context.Context, walkID string, trace *rosterTrace) (*rosterWalk, error) {
	walks := &s.rosterFlights.walks
	if walkID != "" {
		if walk := walks.get(walkID); walk != nil {
			trace.inventoryFrom, trace.walkID = "walk", walk.id
			return walk, nil
		}
	}
	started := time.Now()
	origins, envelopes, err := s.workerRosterOrigins(ctx, trace)
	if err != nil {
		return nil, err
	}
	walk := &rosterWalk{id: walkID, origins: origins, envelopes: envelopes, started: started, inventory: time.Since(started), source: "computed"}
	if walkID == "" {
		walk.id = newRosterWalkID()
	} else {
		walk.source = "walk_expired"
	}
	trace.inventoryFrom, trace.walkID = walk.source, walk.id
	return walk, nil
}

// served records one page of the walk. A page with a next cursor keeps the walk for the next page; the last
// page ends it and writes the walk's one line: pages, rows, how long the whole walk took and its one inventory.
func (s *Store) rosterWalkServed(walk *rosterWalk, principal, parent seam.OpaqueID, rows int, more bool) {
	if walk == nil {
		return
	}
	walks := &s.rosterFlights.walks
	walks.mu.Lock()
	walk.pages++
	walk.rows += rows
	pages, total := walk.pages, walk.rows
	if more {
		walks.keep(walk)
	} else {
		delete(walks.byID, walk.id)
	}
	walks.mu.Unlock()
	if more || s.log == nil {
		return
	}
	elapsed := time.Since(walk.started)
	level := slog.LevelDebug
	if elapsed >= rosterWalkSlow {
		level = slog.LevelInfo
	}
	s.log.Log(context.Background(), level, "conversation: worker roster walk", "module", string(seam.ModuleConversation),
		"walk_id", walk.id, "principal_id", principal, "parent_conversation_id", parent, "pages", pages, "rows", total,
		"inventory_source", walk.source, "inventory_ms", walk.inventory.Milliseconds(), "walk_ms", elapsed.Milliseconds())
}

func (w *rosterWalks) get(id string) *rosterWalk {
	w.mu.Lock()
	defer w.mu.Unlock()
	walk := w.byID[id]
	if walk == nil || w.now().Sub(walk.started) > rosterWalkKeep {
		delete(w.byID, id)
		return nil
	}
	return walk
}

// keep stores walk; w.mu is held. Walks past rosterWalkKeep are dropped, and the oldest when there are too many.
func (w *rosterWalks) keep(walk *rosterWalk) {
	if w.byID == nil {
		w.byID = map[string]*rosterWalk{}
	}
	now := w.now()
	var oldest *rosterWalk
	for id, other := range w.byID {
		if now.Sub(other.started) > rosterWalkKeep {
			delete(w.byID, id)
		} else if other != walk && (oldest == nil || other.started.Before(oldest.started)) {
			oldest = other
		}
	}
	if _, kept := w.byID[walk.id]; !kept && len(w.byID) >= rosterWalkCap && oldest != nil {
		delete(w.byID, oldest.id)
	}
	w.byID[walk.id] = walk
}

func (w *rosterWalks) now() time.Time {
	if w.clock != nil {
		return w.clock()
	}
	return time.Now()
}

func newRosterWalkID() string { return rand.Text()[:16] }
