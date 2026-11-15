package webmcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	indexDebounce   = 5 * time.Second
	indexWriteLimit = 10 * time.Second
	indexRefresh    = 24 * time.Hour
	maxIndexQueue   = 32
	maxIndexMarks   = 256
)

type pendingSite struct {
	origin string
	path   string
	tools  []toolRec
	doc    *siteDoc
	digest string
	due    time.Time
}

type siteMark struct {
	digest string
	wrote  time.Time
}

// indexWriter keeps the Palace discovery index current: one writer goroutine,
// a queue of at most 32 origins, a 5 s debounce, a 10 s limit per write and a
// refresh when the last write is a day old.
type indexWriter struct {
	s       *Service
	mu      sync.Mutex
	pending map[string]*pendingSite
	order   []string
	marks   map[string]siteMark
	ids     map[string]int64
	wake    chan struct{}
	stopped bool // guarded by mu; no queue can refill after worker retirement
	dbMu    sync.Mutex
	dbReady bool
}

func newIndexWriter(s *Service) *indexWriter {
	return &indexWriter{s: s, pending: map[string]*pendingSite{}, marks: map[string]siteMark{},
		ids: map[string]int64{}, wake: make(chan struct{}, 1)}
}

// toolSetDigest identifies a merged tool set by its tools' digests.
func toolSetDigest(recs []toolRec) string {
	digests := make([]string, len(recs))
	for i, rec := range recs {
		digests[i] = rec.digest
	}
	sort.Strings(digests)
	sum := sha256.Sum256([]byte(strings.Join(digests, "\n")))
	return hex.EncodeToString(sum[:])
}

// note queues the origin when its tool set changed or its last write is a day
// old. It never blocks the inbound worker.
func (w *indexWriter) note(origin, path string, recs []toolRec) {
	if origin == "" || len(recs) == 0 || w.s.lifetime.Err() != nil {
		return
	}
	if len(origin) > maxIndexOrigin {
		w.s.log.Warn("webmcp.discovery.dropped", "effect", "tools_not_indexed", "origin_bytes", len(origin), "cause", "origin_too_long_for_index")
		return
	}
	doc := mergeSite(nil, origin, path, recs, time.Now())
	digest := pendingDigest(doc)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped || w.s.lifetime.Err() != nil {
		return
	}
	if p := w.pending[origin]; p != nil {
		p.doc = mergeSite(p.doc, origin, path, recs, time.Now())
		p.digest = pendingDigest(p.doc)
		return
	}
	if mark, ok := w.marks[origin]; ok && mark.digest == digest && time.Since(mark.wrote) < indexRefresh {
		return
	}
	if len(w.order) >= maxIndexQueue {
		oldest := w.order[0]
		w.order = w.order[1:]
		delete(w.pending, oldest)
		w.s.log.Warn("webmcp.discovery.dropped", "effect", "tools_not_indexed", "origin", oldest, "cause", "queue_full", "bound", maxIndexQueue)
	}
	w.pending[origin] = &pendingSite{origin: origin, path: path, tools: recs, doc: doc, digest: digest, due: time.Now().Add(indexDebounce)}
	w.order = append(w.order, origin)
	w.s.log.Debug("webmcp.discovery.queued", "origin", origin, "tools", len(recs), "queue_depth", len(w.order))
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// takeDue pops the oldest queued origin whose debounce has passed, or reports
// how long until the first one is due.
func (w *indexWriter) takeDue() (site *pendingSite, wait time.Duration, any bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.order) == 0 {
		return nil, 0, false
	}
	first := w.pending[w.order[0]]
	if d := time.Until(first.due); d > 0 {
		return nil, d, true
	}
	w.order = w.order[1:]
	delete(w.pending, first.origin)
	return first, 0, true
}

func (w *indexWriter) run(ctx context.Context) {
	defer w.discardPending()
	for {
		if ctx.Err() != nil {
			return
		}
		site, wait, any := w.takeDue()
		if site != nil {
			if w.s.admitDiscoveryWrite() {
				w.write(ctx, site)
			} else {
				w.s.log.Info("webmcp.discovery.not_started", "receipt", true, "origin", site.origin,
					"cause", "service_stopped", "effect", "queued_update_not_written")
			}
			continue
		}
		var timer <-chan time.Time
		var t *time.Timer
		if any {
			t = time.NewTimer(wait)
			timer = t.C
		}
		select {
		case <-ctx.Done():
			if t != nil {
				t.Stop()
			}
			return
		case <-w.wake:
		case <-timer:
		}
		if t != nil {
			t.Stop()
		}
	}
}

func (w *indexWriter) discardPending() {
	w.mu.Lock()
	w.stopped = true
	queued := len(w.pending)
	clear(w.pending)
	w.order = nil
	w.mu.Unlock()
	w.s.log.Info("webmcp.discovery.queue_retired", "receipt", true, "queued_origins", queued,
		"effect", "unstarted_discovery_updates_discarded")
}

// write merges one origin into its Palace memory.
func (w *indexWriter) write(parent context.Context, site *pendingSite) {
	s := w.s
	started := time.Now()
	ctx, cancel := context.WithTimeout(seam.WithWriter(parent, seam.WriterStamp{Kind: seam.WriterKindWebMCPDiscovery}), indexWriteLimit)
	defer cancel()
	id, bytes, command, werr := w.merge(ctx, site)
	if werr != nil {
		s.log.Warn("webmcp.discovery.failed", "effect", "site_tools_not_indexed_in_palace", "origin", site.origin, "cause", werr.Cause, "detail", werr.Detail, "write_ms", time.Since(started).Milliseconds())
		return
	}
	w.mu.Lock()
	if _, known := w.marks[site.origin]; !known && len(w.marks) >= maxIndexMarks {
		for origin := range w.marks { // forget one; its next snapshot writes again
			delete(w.marks, origin)
			break
		}
	}
	w.marks[site.origin] = siteMark{digest: site.digest, wrote: time.Now()}
	w.mu.Unlock()
	toolCount := len(site.tools)
	if site.doc != nil {
		toolCount = len(site.doc.Tools)
	}
	s.log.Info("webmcp.discovery.written", "receipt", true, "origin", site.origin, "memory_id", id, "tools", toolCount,
		"bytes", bytes, "command_id", command, "write_ms", time.Since(started).Milliseconds())
}
