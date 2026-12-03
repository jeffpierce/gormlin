//go:build !palacescale

package palace

// engine_review_cow_watch_test.go - the cowmaps reviewer's independent
// observer of the published-engine invariant (engine_published.go) for the
// copy-on-write commits (engine_cow.go). While a test arms it:
//
//   - every COW commit's base is imaged WHOLE (a gob round trip: every scalar,
//     every Memory, Edge, run target and issue, not just map identity) when its
//     candidate is shared, and compared when that candidate is published;
//   - every engine a COW commit publishes is imaged at publish, under the
//     Store lock, and compared again when the test ends;
//   - a poller records every engine any path publishes (checkpoints, reloads,
//     whole-snapshot commits) and images it off the lock;
//   - pure readers walk every recorded engine without ever taking the Store
//     lock, so under -race a write through one is an unsynchronized write;
//   - a commit that never published (it failed) has its base compared at the
//     end, so a failed commit that wrote what readers hold is caught too.

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var cowReviewNames = []string{"main", "second", AgentsDatabase}

// cowReviewServer embeds after delay and refuses any input holding FAILME,
// so an index run records a failed target and an issue.
func cowReviewServer(t *testing.T, delay time.Duration) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"test-embed:latest","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
		case "/api/embed":
			body, _ := io.ReadAll(r.Body)
			time.Sleep(delay)
			if bytes.Contains(body, []byte("FAILME")) {
				http.Error(w, "review refusal", http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"model":"test-embed:latest","embeddings":[[0.3,0.5,0.7]]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func init() {
	// Runs after engine_cow_verify_test.go's init (file order), so it keeps
	// that check and adds this one; a test that armed the watch and saw no
	// commit fails, so a changed init order cannot pass silently.
	cowVerify = func(c *engineCOW, published bool) {
		verifyBaseUnwritten(c, published)
		if w := cowWatchArmed.Load(); w != nil {
			w.see(c, published)
		}
	}
}

var cowWatchArmed atomic.Pointer[cowWatch]

type cowImaged struct {
	snap  *snapshotData
	image *snapshotData
	what  string
}

type cowWatch struct {
	mu        sync.Mutex
	inFlight  map[*engineCOW]cowImaged
	kept      []cowImaged
	seen      map[*snapshotData]bool
	commits   map[string]int
	failures  []string
	engines   atomic.Pointer[[]*snapshotData]
	stop      chan struct{}
	done      sync.WaitGroup
	walked    atomic.Int64
	published int
}

// armCOWWatch starts the watch on store for names; the returned func stops
// it and reports every write it found.
func armCOWWatch(store *Store, names []string, readers int) *cowWatch {
	w := &cowWatch{inFlight: map[*engineCOW]cowImaged{}, seen: map[*snapshotData]bool{}, commits: map[string]int{}, stop: make(chan struct{})}
	empty := []*snapshotData{}
	w.engines.Store(&empty)
	w.poll(store, names)
	cowWatchArmed.Store(w)
	w.done.Add(1)
	go func() { // poller
		defer w.done.Done()
		for {
			select {
			case <-w.stop:
				return
			case <-time.After(200 * time.Microsecond):
			}
			w.poll(store, names)
		}
	}()
	for r := 0; r < readers; r++ {
		w.done.Add(1)
		go func(r int) { // pure readers: never take the Store lock
			defer w.done.Done()
			local := *w.engines.Load()
			for i := 0; ; i++ {
				select {
				case <-w.stop:
					return
				default:
				}
				if r > 0 && i%64 == 0 { // reader 0 keeps only the engines it started with
					local = *w.engines.Load()
				}
				sum := 0.0
				for _, snap := range local {
					sum += reviewWalk(snap)
				}
				w.walked.Add(int64(len(local)))
				_ = sum
			}
		}(r)
	}
	return w
}

func (w *cowWatch) poll(store *Store, names []string) {
	var fresh []*snapshotData
	store.mu.Lock()
	for _, name := range names {
		if p := store.published[name]; p != nil {
			fresh = append(fresh, p.snap)
		}
	}
	store.mu.Unlock()
	for _, snap := range fresh {
		w.remember(snap, "poll", nil)
	}
}

// remember keeps snap and its image (taken now unless given).
func (w *cowWatch) remember(snap *snapshotData, what string, image *snapshotData) {
	w.mu.Lock()
	known := w.seen[snap]
	w.seen[snap] = true
	w.mu.Unlock()
	if known && image == nil {
		return
	}
	if image == nil {
		image = snapshotImage(snap)
	}
	w.mu.Lock()
	w.kept = append(w.kept, cowImaged{snap: snap, image: image, what: what})
	if !known {
		list := append(append([]*snapshotData(nil), *w.engines.Load()...), snap)
		w.engines.Store(&list)
	}
	w.mu.Unlock()
}

// see is cowVerify's second half: called under the Store lock.
func (w *cowWatch) see(c *engineCOW, published bool) {
	if !published {
		image := snapshotImage(c.base)
		w.mu.Lock()
		w.inFlight[c] = cowImaged{snap: c.base, image: image, what: c.op + " on " + c.database}
		w.mu.Unlock()
		return
	}
	w.mu.Lock()
	base, ok := w.inFlight[c]
	delete(w.inFlight, c)
	w.commits[c.op]++
	w.published++
	w.mu.Unlock()
	if ok {
		if field := firstEngineDifference(snapshotImage(c.base), base.image); field != "" {
			w.fail("commit %s wrote its base between share and publish: %s (copied %v)", base.what, field, c.copied)
		}
	}
	w.remember(c.next, "published by "+c.op+" on "+c.database, snapshotImage(c.next))
}

func (w *cowWatch) fail(format string, args ...any) {
	w.mu.Lock()
	w.failures = append(w.failures, fmt.Sprintf(format, args...))
	w.mu.Unlock()
}

// finish stops the watch and compares every image it kept with the engine
// as it is now. It returns the failures and a one-line summary.
func (w *cowWatch) finish() ([]string, string) {
	cowWatchArmed.CompareAndSwap(w, nil)
	close(w.stop)
	w.done.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, kept := range w.kept {
		if field := firstEngineDifference(snapshotImage(kept.snap), kept.image); field != "" {
			w.failures = append(w.failures, fmt.Sprintf("engine %s was written after it was published: %s", kept.what, field))
		}
	}
	for c, base := range w.inFlight {
		if field := firstEngineDifference(snapshotImage(c.base), base.image); field != "" {
			w.failures = append(w.failures, fmt.Sprintf("unpublished commit %s wrote its base: %s (copied %v)", base.what, field, c.copied))
		}
	}
	summary := fmt.Sprintf("cow commits published=%d unpublished=%d by op=%v; engines imaged=%d distinct=%d; reader walks=%d",
		w.published, len(w.inFlight), w.commits, len(w.kept), len(w.seen), w.walked.Load())
	return append([]string(nil), w.failures...), summary
}
