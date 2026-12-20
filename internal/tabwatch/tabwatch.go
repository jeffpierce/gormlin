// Package tabwatch is the harness-side observer behind the browser_tab
// heartbeat trigger kind: it watches the open browser tab a browser_tab
// schedule names and reports when the watched element's text changes.
//
// A want is (url, selector), the set the enabled browser_tab trigger schedules
// name (heartbeat Store.TriggerTabWants, handed here by the heartbeat runtime).
// Read measures the matching open tab; this package owns the change rule:
//
//   - the first observation is a baseline and never fires;
//   - a change fires only once it has been QUIET FOR TWO SAMPLES: two
//     consecutive reads that agree and differ from the last reported text. A
//     streamed answer that pauses for more than one interval and resumes can
//     still fire once mid-stream; the trigger's min gap and while-busy rule and
//     the woken agent reading the page as it is now bound that;
//   - a read that failed or found nothing clears the pending change, so a gap
//     in observation is not the confirmation;
//   - Read returns a bounded digest, never page text, and the service compares
//     SHA-256 of that digest, so it holds no page text either;
//   - a want whose tab or element is missing keeps its baseline, so a page
//     that comes back is compared, not fired blind.
//
// Notify names the want (page URL and selector), never content: the heartbeat
// notice that makes the schedule due carries no text; the woken agent reads
// the tab itself.
package tabwatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/url"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadFunc measures one want and returns a bounded digest of the watched
// element's text (length and hashes, never the text itself, so a long or
// escape-heavy element cannot overflow the renderer reply). found is false
// when the tab or the element is not there now, or the page was not the want's
// URL; err is a read that failed and says nothing about the page.
type ReadFunc func(ctx context.Context, want seam.BrowserTabWant) (digest string, found bool, err error)

// NotifyFunc reports that the watched element's text changed: it names the
// want (page URL and selector), never content. Called on the watch goroutine,
// outside the lock.
type NotifyFunc func(want seam.BrowserTabWant)

// Config is the host-owned authority set. Read is required; a nil Notify drops
// the notice (logged).
type Config struct {
	Lifetime context.Context
	Log      *slog.Logger
	Read     ReadFunc
	Notify   NotifyFunc
	// Interval is the least time between two observation passes (default 1 s).
	Interval time.Duration
}

// Service watches the current want set. SetWants replaces it; the heartbeat
// runtime's trigger loop is the one caller.
type Service struct {
	cfg   Config
	wake  chan struct{}
	mu    sync.Mutex
	wants []seam.BrowserTabWant
	seen  map[wantKey]*watchState
}

type wantKey struct {
	url, selector string
}

// watchState is what the service remembers per want: the hash last reported
// (baseline or firing) and the hash seen on the previous read. It never holds
// the text.
type watchState struct {
	reported [sha256.Size]byte
	previous [sha256.Size]byte
}

// New builds the service and starts its watch goroutine. The goroutine ends
// with cfg.Lifetime.
func New(cfg Config) *Service {
	if cfg.Lifetime == nil {
		cfg.Lifetime = context.Background()
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	cfg.Log = cfg.Log.With("module", "tabwatch")
	if cfg.Interval <= 0 {
		cfg.Interval = time.Second
	}
	s := &Service{cfg: cfg, wake: make(chan struct{}, 1), seen: map[wantKey]*watchState{}}
	go s.loop()
	return s
}

// SetWants replaces the watched set. It is safe to call from any goroutine; a
// passing observation run picks the new set up at once.
func (s *Service) SetWants(wants []seam.BrowserTabWant) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.wants = append([]seam.BrowserTabWant(nil), wants...)
	s.mu.Unlock()
	s.cfg.Log.Info("tabwatch.wants", "receipt", true, "watched_tabs", len(wants))
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) loop() {
	ticker := time.NewTicker(s.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.cfg.Lifetime.Done():
			return
		case <-s.wake:
			s.pass()
		case <-ticker.C:
			s.pass()
		}
	}
}

// readTimeout bounds one want's measurement; the CEF read budget is 5 s.
const readTimeout = 5 * time.Second

// pass reads every current want once and settles what changed. A want whose
// read failed or found nothing keeps its baseline and loses its pending
// change.
func (s *Service) pass() {
	s.mu.Lock()
	wants := append([]seam.BrowserTabWant(nil), s.wants...)
	// Forget wants nobody names any more, so a removed watch leaves no state.
	current := make(map[wantKey]bool, len(wants))
	for _, w := range wants {
		current[wantKey{w.URL, w.Selector}] = true
	}
	for k := range s.seen {
		if !current[k] {
			delete(s.seen, k)
		}
	}
	s.mu.Unlock()

	for _, w := range wants {
		if s.cfg.Lifetime.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(s.cfg.Lifetime, readTimeout)
		digest, found, err := s.cfg.Read(ctx, w)
		cancel()
		if err != nil {
			s.cfg.Log.Debug("tabwatch.read_failed", "url", logURL(w.URL), "selector_bytes", len(w.Selector), "cause", err.Error())
			s.clearCandidate(w)
			continue
		}
		if !found {
			s.clearCandidate(w)
			continue
		}
		s.observe(w, sha256.Sum256([]byte(digest)))
	}
}

// clearCandidate forgets a change that had not settled yet when a read failed
// or found nothing: a change is confirmed by two consecutive reads with
// nothing in between, so a gap in observation does not count as the
// confirmation.
func (s *Service) clearCandidate(w seam.BrowserTabWant) {
	s.mu.Lock()
	if st := s.seen[wantKey{w.URL, w.Selector}]; st != nil {
		st.previous = st.reported
	}
	s.mu.Unlock()
}

// observe applies the change rule to one want's current digest hash and calls
// Notify when a change has settled. The lock is held only to read and write
// the state, never across Notify.
func (s *Service) observe(w seam.BrowserTabWant, hash [sha256.Size]byte) {
	key := wantKey{w.URL, w.Selector}
	s.mu.Lock()
	st := s.seen[key]
	if st == nil {
		s.seen[key] = &watchState{reported: hash, previous: hash}
		s.mu.Unlock()
		return
	}
	fire := false
	switch {
	case hash == st.reported:
		// Back to what was last reported (or never left it).
		st.previous = hash
	case hash == st.previous:
		// A change that held from the previous read: settled.
		fire = true
		st.reported, st.previous = hash, hash
	default:
		// Moving: remember where it was and wait for the next read.
		st.previous = hash
	}
	notify := s.cfg.Notify
	s.mu.Unlock()
	if !fire {
		return
	}
	s.cfg.Log.Info("tabwatch.change", "receipt", true, "url", logURL(w.URL), "selector_bytes", len(w.Selector))
	if notify == nil {
		s.cfg.Log.Warn("tabwatch.notify_unavailable", "url", logURL(w.URL), "effect", "the change was observed and dropped")
		return
	}
	notify(w)
}

// BindNotify sets the notice sink once the heartbeat runtime exists. Before it
// is bound (or when it stays nil) a settled change is logged and dropped.
func (s *Service) BindNotify(fn NotifyFunc) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.cfg.Notify = fn
	s.mu.Unlock()
}

// logURL names a page address in a log line by its scheme and a short hash,
// never the address itself: a URL can carry private data (heartbeat uriFields
// has the same shape).
func logURL(raw string) string {
	scheme := "none"
	if parsed, err := url.Parse(raw); err == nil && parsed.Scheme != "" {
		scheme = parsed.Scheme
	}
	sum := sha256.Sum256([]byte(raw))
	return scheme + ":" + hex.EncodeToString(sum[:4])
}
