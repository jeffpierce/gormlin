package routing

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Section is the settings.json section API (settingsfile.File satisfies it).
type Section interface {
	Read(section string, v any) (bool, error)
	Write(section string, v any) error
}

const sectionName = "route_pools"

// document is the route_pools section: the saved pools and the operator's
// vendor preference for Auto (vendor_order.go), written together.
type document struct {
	Pools       []Pool   `json:"pools"`
	VendorOrder []string `json:"vendor_order,omitempty"`
}

// Store keeps pools in the route_pools section of settings.json. One mutex
// serializes read-modify-write so two Admin edits never lose each other.
type Store struct {
	sec  Section
	log  *slog.Logger
	mu   sync.Mutex
	sink atomic.Pointer[poolSinkBox]
	// legacyReported is the pools whose old tiers were read as levels this
	// process (store_legacy.go), so each is reported once.
	legacyReported map[string]bool
}

type poolSinkBox struct{ sink seam.StateChangeSink }

// SetStateChangeSink gives the store the sink pool changes are reported through. A conversation whose agent
// preference or default names a pool resolves to a different choice when the pool changes, so every conversation's
// model choice may have moved (scope "*").
func (s *Store) SetStateChangeSink(sink seam.StateChangeSink) { s.sink.Store(&poolSinkBox{sink: sink}) }

func (s *Store) changed() {
	if box := s.sink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicConversationModelChoice, "*", 0)
	}
}

func NewStore(sec Section, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{sec: sec, log: log.With(seam.LogKeyModule, string(seam.ModuleRouting))}
}

func (s *Store) load() ([]Pool, error) {
	doc, err := s.loadDoc()
	return doc.Pools, err
}

func (s *Store) loadDoc() (document, error) {
	var doc legacyDocument
	if _, err := s.sec.Read(sectionName, &doc); err != nil {
		return document{}, fmt.Errorf("read route pools: %w", err)
	}
	return document{Pools: s.levelsFromLegacy(doc), VendorOrder: doc.VendorOrder}, nil
}

// List returns every pool in saved order.
func (s *Store) List(context.Context) ([]Pool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

// Get returns one pool; ok is false when no pool has the ID.
func (s *Store) Get(_ context.Context, id string) (Pool, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pools, err := s.load()
	if err != nil {
		return Pool{}, false, err
	}
	for _, p := range pools {
		if p.ID == id {
			return p, true, nil
		}
	}
	return Pool{}, false, nil
}

// Save creates (empty ID) or replaces a pool after validating it. Names are
// unique so a chip label names exactly one pool.
func (s *Store) Save(_ context.Context, pool Pool) (Pool, error) {
	if err := pool.Validate(); err != nil {
		return Pool{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.loadDoc()
	if err != nil {
		return Pool{}, err
	}
	pools := doc.Pools
	created := pool.ID == ""
	if created {
		pool.ID = "pool-" + string(seam.NewOpaqueID())
	}
	replaced := false
	for i, p := range pools {
		if p.Name == pool.Name && p.ID != pool.ID {
			return Pool{}, fmt.Errorf("another pool is already named %q", pool.Name)
		}
		if p.ID == pool.ID {
			pools[i], replaced = pool, true
		}
	}
	if !replaced {
		if !created {
			s.logPoolItem(seam.ConfigItemEdit, pool.ID, "not_found", "pool", pool.Name)
			return Pool{}, poolMissing()
		}
		if len(pools) >= MaxPools {
			return Pool{}, fmt.Errorf("at most %d pools are allowed", MaxPools)
		}
		pools = append(pools, pool)
	}
	if err := s.sec.Write(sectionName, document{Pools: pools, VendorOrder: doc.VendorOrder}); err != nil {
		return Pool{}, fmt.Errorf("write route pools: %w", err)
	}
	op := seam.ConfigItemEdit
	if created {
		op = seam.ConfigItemAdd
	}
	s.logPoolItem(op, pool.ID, "applied", "pool", pool.Name, "members", len(pool.Members), "on_failure", pool.OnFailure)
	s.changed()
	return pool, nil
}

// Delete removes a pool. Choices that still name it fail at the next send with
// a typed pool_missing cause; they are never silently repointed. A pool that
// is already gone is a success: what the operator asked for already holds.
func (s *Store) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.loadDoc()
	if err != nil {
		return err
	}
	pools := doc.Pools
	kept := pools[:0:0]
	for _, p := range pools {
		if p.ID != id {
			kept = append(kept, p)
		}
	}
	if len(kept) == len(pools) {
		s.logPoolItem(seam.ConfigItemRemove, id, "already_removed")
		return nil
	}
	if err := s.sec.Write(sectionName, document{Pools: kept, VendorOrder: doc.VendorOrder}); err != nil {
		return fmt.Errorf("write route pools: %w", err)
	}
	s.logPoolItem(seam.ConfigItemRemove, id, "applied")
	s.changed()
	return nil
}
