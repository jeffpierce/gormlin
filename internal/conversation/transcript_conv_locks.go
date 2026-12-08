package conversation

import (
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Transcript locks are per conversation, so a long hold in one conversation (a
// cold parse of a 38 MB file, the fsync of an append, a commit) never makes
// another conversation wait.
//
// Each conversation has two locks, always taken commit lock first, then state
// lock, never the reverse.
//
// The commit lock serializes one conversation's commit from head comparison
// through result-line publication, and its archive, restore and delete. It is
// held across calls that take the state lock themselves (AppendMessage,
// FindResult, AppendFact...), so it has to be a different lock from the state
// lock: merging them would make those calls re-lock a held mutex.
//
// The state lock guards that conversation's parsed state, its appends and the
// placement of its file. It is what the old store-wide TranscriptFiles.mu was,
// narrowed to one conversation.
//
// The commit lock is taken before hub.mu (agent_routes.go, commitPairCore).
// A goroutine holds at most one state lock, except lockConvs, which takes
// several in sorted id order, so no cycle between state locks exists. The work
// replay pin takes one conversation's lock at a time (work_replay_pin_build.go).
//
// convLocks.mu and TranscriptFiles.mapMu guard maps only and are never held
// across I/O, a conversation lock or a log call.
type convLockEntry struct {
	state        sync.Mutex
	commit       sync.Mutex
	indexWriter  sync.Mutex // writer readiness and fold ownership, acquired before commit/state
	indexFolds   *transcriptIndexFolds
	indexFoldCut transcriptIndexBinding
	indexLive    *transcriptSidecarManifest // guarded by state
	// holder names who took the state lock last and how long it waited, so
	// state() can say who a cold parse ran for (transcript_parse_log.go). It is
	// stored after the lock is taken and read by the holder, never for control.
	holder atomic.Pointer[convHolder]
}

type convHolder struct {
	site string
	wait time.Duration
}

type convLocks struct {
	mu      sync.Mutex
	entries map[string]*convLockEntry
}

const (
	lockSlowWait = 250 * time.Millisecond
	lockSlowHold = 500 * time.Millisecond
)

func (f *TranscriptFiles) convEntry(id string) *convLockEntry {
	f.locks.mu.Lock()
	defer f.locks.mu.Unlock()
	if f.locks.entries == nil {
		f.locks.entries = make(map[string]*convLockEntry)
	}
	entry := f.locks.entries[id]
	if entry == nil {
		entry = &convLockEntry{}
		f.locks.entries[id] = entry
	}
	return entry
}

// lockConv takes the conversation's state lock and returns its unlock. site
// names the caller in the 'conversation transcript lock slow' line.
func (f *TranscriptFiles) lockConv(id, site string) func() {
	entry := f.convEntry(id)
	return f.acquire(&entry.state, id, site, "state", &entry.holder)
}

func (f *TranscriptFiles) sidecarStateLock(id, site string, report *transcriptIndexReadReport) func() {
	start := time.Now()
	unlock := f.lockConv(id, site)
	report.StateWait += time.Since(start)
	held := time.Now()
	return func() {
		report.StateHold += time.Since(held)
		unlock()
	}
}

// lockCommit takes the conversation's commit lock (taken before its state lock).
func (f *TranscriptFiles) lockCommit(id, site string) func() {
	return f.acquire(&f.convEntry(id).commit, id, site, "commit", nil)
}

// lockConvs takes the state locks of several conversations in sorted id order
// and returns one unlock for all of them.
func (f *TranscriptFiles) lockConvs(site string, ids ...string) func() {
	return f.lockMany(site, ids, f.lockConv)
}

// lockCommits is lockConvs for commit locks.
func (f *TranscriptFiles) lockCommits(site string, ids ...string) func() {
	return f.lockMany(site, ids, f.lockCommit)
}

func (f *TranscriptFiles) lockMany(site string, ids []string, lock func(id, site string) func()) func() {
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	unlocks := make([]func(), 0, len(sorted))
	for i, id := range sorted {
		if i > 0 && sorted[i-1] == id {
			continue
		}
		unlocks = append(unlocks, lock(id, site))
	}
	return func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}
}

func (f *TranscriptFiles) acquire(mu *sync.Mutex, id, site, kind string, holder *atomic.Pointer[convHolder]) func() {
	requested := time.Now()
	mu.Lock()
	acquired := time.Now()
	wait := acquired.Sub(requested)
	if holder != nil {
		holder.Store(&convHolder{site: site, wait: wait})
	}
	released := false
	return func() {
		if released {
			return
		}
		released = true
		hold := time.Since(acquired)
		mu.Unlock()
		if wait >= lockSlowWait || hold >= lockSlowHold {
			slog.Default().Info("conversation transcript lock slow", "module", string(seam.ModuleConversation),
				"conversation_id", id, "site", site, "lock", kind, "wait_ms", wait.Milliseconds(), "hold_ms", hold.Milliseconds())
		}
	}
}

// The maps below are guarded by mapMu alone. A caller that goes on to read or
// change a conversation's state does so under that conversation's state lock;
// the helpers never take a conversation lock.

// openState is the parse cache's copy of the conversation, nil when it holds
// none. A hit counts as a use for the cache's least-recently-used order.
func (f *TranscriptFiles) openState(id string) *transcriptFileState {
	f.mapMu.Lock()
	defer f.mapMu.Unlock()
	state := f.open[id]
	if state != nil {
		f.cache.touchLocked(id)
	}
	return state
}

// putOpen keeps a parsed state of bytes transcript bytes in the cache; a
// cache over its budget then drops what is least recently used and not in use.
func (f *TranscriptFiles) putOpen(id string, state *transcriptFileState, bytes int64) {
	f.mapMu.Lock()
	if f.open == nil {
		f.open = make(map[string]*transcriptFileState)
	}
	f.open[id] = state
	over := f.cache.putLocked(id, state, bytes)
	f.mapMu.Unlock()
	if over {
		f.startEviction()
	}
}

// dropOpen forgets the conversation's parsed state for good (archive, restore,
// delete): the next parse derives everything again.
func (f *TranscriptFiles) dropOpen(id string) {
	f.mapMu.Lock()
	defer f.mapMu.Unlock()
	delete(f.open, id)
	f.cache.dropLocked(id)
	delete(f.cache.evicted, id)
}

// dropOpenIf drops the parsed state only while it is still the one the caller
// saw, so a state another goroutine installed since is kept.
func (f *TranscriptFiles) dropOpenIf(id string, seen *transcriptFileState) bool {
	f.mapMu.Lock()
	defer f.mapMu.Unlock()
	if f.open[id] != seen {
		return false
	}
	delete(f.open, id)
	f.cache.dropLocked(id)
	return true
}

func (f *TranscriptFiles) openIDs() map[string]*transcriptFileState {
	f.mapMu.Lock()
	defer f.mapMu.Unlock()
	out := make(map[string]*transcriptFileState, len(f.open))
	for id, state := range f.open {
		out[id] = state
	}
	return out
}
