// Package readsnap keeps bounded host-side snapshots of browser reads (page
// text, element lists, accessibility nodes, fetched pages) and serves them in
// pages by opaque cursor, so paging never re-walks a live page that changes.
package readsnap

import (
	"container/list"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"strconv"
	"sync"
	"time"
)

// Bounds from the shared contract (Jeff, 2026-12-01 "A, add extras").
const (
	DefaultMaxSnapshotBytes = 8 << 20  // content bytes of one snapshot
	DefaultMaxStoreBytes    = 64 << 20 // accounted bytes of all snapshots
	DefaultMaxPerOwner      = 4        // snapshots per tab (or per fetch)
	DefaultIdleTTL          = 10 * time.Minute
	DefaultTombstones       = 1024 // dropped ids remembered for cursor_stale reasons

	DefaultTextPageUnits = 20000 // UTF-16 units per text page
	DefaultItemsPerPage  = 256   // items per items page
	ItemPageBudgetBytes  = 20000 // about this many JSON bytes per items page
)

// entryOverhead is accounted per snapshot on top of its bytes, so many tiny
// snapshots (one per fetch) still meet the store total.
const entryOverhead = 256

// Shape is what a snapshot holds.
type Shape string

const (
	ShapeText  Shape = "text"  // positions are UTF-16 code units
	ShapeItems Shape = "items" // positions are item indexes
)

// WalkStats is how the one extraction walk went.
type WalkStats struct {
	VisitedNodes int
	WalkMs       int64
}

// Meta describes the snapshot. Selector and MatchCount are set when the read
// was scoped to a container. TakenAt zero means the store clock at Put.
type Meta struct {
	URL                   string
	Run                   string // the run whose project read boundary the read passed, or ""
	Title                 string
	Selector              string
	MatchCount            int
	Source                string
	IgnoredNodesAvailable bool
	IgnoredNodesCause     string
	UnavailableRoles      map[string]string
	TakenAt               time.Time
	LoadUnfinished        bool // the page was read before it had finished loading
	Walk                  WalkStats
}

// Options configure a Store; zero fields take the defaults above.
type Options struct {
	Logger           *slog.Logger
	Now              func() time.Time
	MaxSnapshotBytes int64
	MaxStoreBytes    int64
	MaxPerOwner      int
	IdleTTL          time.Duration
	Tombstones       int
}

type entry struct {
	id, owner, kind string
	shape           Shape
	meta            Meta
	text            *textContent
	items           []json.RawMessage
	bytes           int64 // content bytes (the size_limit measure)
	cost            int64 // accounted against MaxStoreBytes
	lastUsed        time.Time
	elem            *list.Element
}

// Store is safe for concurrent use. Content is immutable once stored, so pages
// are cut outside the lock.
type Store struct {
	opt      Options
	log      *slog.Logger
	now      func() time.Time
	key      []byte
	instance string

	mu     sync.Mutex
	seq    uint64
	byID   map[string]*entry
	owners map[string]int
	lru    *list.List // front = most recently used
	total  int64
	tombs  tombRing
	streak pressureStreak
	epochs epochBook

	timed      bool        // real clock: the idle sweep timer runs (sweep.go)
	sweepTimer *time.Timer // armed while the store holds a snapshot
}

// New makes a Store. Its cursor key and instance id are random per process.
func New(opt Options) *Store {
	timed := opt.Now == nil
	if opt.Logger == nil {
		opt.Logger = slog.Default()
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.MaxSnapshotBytes <= 0 {
		opt.MaxSnapshotBytes = DefaultMaxSnapshotBytes
	}
	if opt.MaxStoreBytes <= 0 {
		opt.MaxStoreBytes = DefaultMaxStoreBytes
	}
	if opt.MaxPerOwner <= 0 {
		opt.MaxPerOwner = DefaultMaxPerOwner
	}
	if opt.IdleTTL <= 0 {
		opt.IdleTTL = DefaultIdleTTL
	}
	if opt.Tombstones <= 0 {
		opt.Tombstones = DefaultTombstones
	}
	key, inst := make([]byte, 32), make([]byte, 4)
	_, _ = rand.Read(key) // crypto/rand.Read never fails on supported platforms
	_, _ = rand.Read(inst)
	return &Store{
		opt: opt, log: opt.Logger, now: opt.Now, key: key, instance: hex.EncodeToString(inst),
		byID: map[string]*entry{}, owners: map[string]int{}, lru: list.New(),
		tombs: newTombRing(opt.Tombstones), timed: timed,
	}
}

// SnapshotCap is the per-snapshot content cap in bytes; extraction walks stop
// there and report the measured size through SizeLimit.
func (s *Store) SnapshotCap() int64 { return s.opt.MaxSnapshotBytes }

// PutRequest names the owner (a tab id, or one fetch) and kind (the action and
// format, e.g. "read_page.text"; cursors are bound to both) and how to serve
// the first page: from Position, or the last page with FromEnd. Limit is the
// page size (UTF-16 units or items); 0 takes the default. Epoch is the
// store's Epoch() captured before the walk (0 = unchecked; see epoch.go).
type PutRequest struct {
	Owner, Kind string
	Meta        Meta
	Position    int
	FromEnd     bool
	Limit       int
	Epoch       uint64
}

// PutText stores text as a fresh snapshot and returns its first (or last) page.
func (s *Store) PutText(req PutRequest, text string) (Page, error) {
	n := int64(len(text))
	if n > s.opt.MaxSnapshotBytes {
		return Page{}, s.SizeLimit(req.Owner, req.Kind, n, req.Meta.Selector != "")
	}
	return s.put(req, &entry{shape: ShapeText, text: newTextContent(text), bytes: n})
}

// PutItems stores items (each one JSON value) and returns the first (or last) page.
func (s *Store) PutItems(req PutRequest, items []json.RawMessage) (Page, error) {
	var n int64
	for _, it := range items {
		n += int64(len(it))
	}
	if n > s.opt.MaxSnapshotBytes {
		return Page{}, s.SizeLimit(req.Owner, req.Kind, n, req.Meta.Selector != "")
	}
	return s.put(req, &entry{shape: ShapeItems, items: items, bytes: n, cost: int64(len(items)) * 24})
}

// SizeLimit logs the WARN and returns the typed size_limit refusal. Put calls
// it; an extraction that stopped at SnapshotCap calls it with its measure.
func (s *Store) SizeLimit(owner, kind string, measured int64, selectorPresent bool) *Error {
	s.log.Warn("browser read snapshot refused: content over the per-snapshot cap", "module", "browser",
		"component", "readsnap", "code", CodeSizeLimit, "owner", owner, "kind", kind,
		"measured_bytes", measured, "cap_bytes", s.opt.MaxSnapshotBytes, "selector_present", selectorPresent)
	return &Error{Code: CodeSizeLimit, MeasuredBytes: measured, CapBytes: s.opt.MaxSnapshotBytes}
}

func (s *Store) put(req PutRequest, e *entry) (Page, error) {
	now := s.now()
	if req.Meta.TakenAt.IsZero() {
		req.Meta.TakenAt = now
	}
	e.owner, e.kind, e.meta, e.lastUsed = req.Owner, req.Kind, req.Meta, now
	e.cost += e.bytes + entryOverhead + int64(len(e.owner)+len(e.kind)+len(e.meta.URL)+len(e.meta.Title)+len(e.meta.Selector))

	s.mu.Lock()
	if refusal := s.epochStaleLocked(req.Owner, req.Epoch); refusal != nil {
		s.mu.Unlock()
		s.log.Debug("browser read snapshot refused: owner invalidated during the read", "module", "browser",
			"component", "readsnap", "owner", req.Owner, "kind", req.Kind, "reason", refusal.Reason, "epoch", req.Epoch)
		return Page{}, refusal
	}
	s.seq++
	e.id = s.instance + "-" + strconv.FormatUint(s.seq, 10)
	s.sweepLocked(now)
	s.makeRoomLocked(e, now)
	e.elem = s.lru.PushFront(e)
	s.byID[e.id] = e
	s.owners[e.owner]++
	s.total += e.cost
	s.armSweepLocked(now)
	total, count := s.total, len(s.byID)
	s.mu.Unlock()

	s.log.Debug("browser read snapshot stored", "module", "browser", "component", "readsnap",
		"snapshot_id", e.id, "owner", e.owner, "kind", e.kind, "cost_bytes", e.cost,
		"store_bytes", total, "store_snapshots", count)
	dir, pos := dirForward, req.Position
	if req.FromEnd {
		dir, pos = dirBackward, e.total()
	}
	p := s.serve(e, dir, pos, req.Limit, now)
	s.logPage("browser read snapshot taken", e, p, dir)
	return p, nil
}

// PageRequest serves a page of an existing snapshot by cursor. Limit 0 keeps
// the page size the cursor was minted with.
type PageRequest struct {
	Owner, Kind string
	Cursor      string
	Limit       int
}

// Page serves one page from the snapshot the cursor names, without any new walk.
func (s *Store) Page(req PageRequest) (Page, error) {
	c, perr := s.parse(req.Cursor, req.Owner, req.Kind)
	if perr != nil {
		s.logRefused(req, c.Snapshot, perr)
		return Page{}, perr
	}
	now := s.now()
	s.mu.Lock()
	s.sweepLocked(now)
	e := s.byID[c.Snapshot]
	if e != nil {
		e.lastUsed = now
		s.lru.MoveToFront(e.elem)
	}
	reason, known := s.tombs.get(c.Snapshot)
	s.mu.Unlock()
	if e == nil {
		if !known {
			reason = ReasonUnknown
		}
		err := stale(c.Snapshot, reason)
		s.logRefused(req, c.Snapshot, err)
		return Page{}, err
	}
	if c.Pos > e.total() {
		err := invalid(InvalidPosition)
		s.logRefused(req, c.Snapshot, err)
		return Page{}, err
	}
	limit := req.Limit
	if limit <= 0 {
		limit = c.Limit
	}
	p := s.serve(e, c.Dir, c.Pos, limit, now)
	s.logPage("browser read page served", e, p, c.Dir)
	return p, nil
}

func (e *entry) total() int {
	if e.shape == ShapeText {
		return e.text.units
	}
	return len(e.items)
}
