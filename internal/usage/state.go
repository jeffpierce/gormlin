package usage

import (
	"sort"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

// attemptState is everything the process knows about one provider request.
// A request that reached the provider is appended to the usage log when it
// finishes; until then, and for requests that never left (held, refused), it
// is in-process state that ends with the process.
type attemptState struct {
	view seam.UsageAttemptView
	// baseline and cumulative are a native thread's lifetime counters before
	// this request and as of its latest observation.
	baseline, cumulative *seam.UsageCounters
	// reserved: the request holds a request-count slot until it reaches the
	// provider or is released as never sent.
	reserved     bool
	effectMarked bool
	released     bool
}

// book is the in-memory set of attempts, readable by many and written one
// operation at a time (Store.opMu).
type book struct {
	mu       sync.RWMutex
	attempts map[seam.OpaqueID]attemptState
	// gen counts writes in this process so a measurement taken before the
	// admission writer can be recognized as stale. It is not persisted.
	gen uint64
}

func (b *book) generation() uint64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.gen
}

func newBook() *book { return &book{attempts: map[seam.OpaqueID]attemptState{}} }

func (b *book) get(id seam.OpaqueID) (attemptState, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	st, ok := b.attempts[id]
	return st, ok
}

func (b *book) put(st attemptState) {
	b.mu.Lock()
	b.attempts[st.view.Attribution.AttemptID] = st
	b.gen++
	b.mu.Unlock()
}

// matching returns copies of the attempts for which keep is true, newest
// admission first (ties by attempt id, descending).
func (b *book) matching(keep func(*attemptState) bool) []attemptState {
	b.mu.RLock()
	out := make([]attemptState, 0)
	for _, st := range b.attempts {
		st := st
		if keep(&st) {
			out = append(out, st)
		}
	}
	b.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		a, c := out[i].view.Attribution, out[j].view.Attribution
		if !a.AdmittedAt.Equal(c.AdmittedAt) {
			return a.AdmittedAt.After(c.AdmittedAt)
		}
		return a.AttemptID > c.AttemptID
	})
	return out
}

func views(states []attemptState) []seam.UsageAttemptView {
	out := make([]seam.UsageAttemptView, len(states))
	for i := range states {
		out[i] = states[i].view
	}
	return out
}

// replay loads the request lines of the usage log into memory at startup.
func (b *book) replay(log *usagelog.Log) (lines int) {
	log.Replay(func(line usagelog.Line) {
		if line.Kind != usagelog.KindRequest || line.Request == nil {
			return
		}
		b.put(stateFromLine(line))
		lines++
	})
	return lines
}
