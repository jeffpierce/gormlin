package billing

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

type Fetcher func(context.Context, seam.BillingSourceConfig, time.Time, time.Time) (seam.BillingReport, error)

const (
	refreshInterval = time.Minute
	refreshTimeout  = 30 * time.Second
	workerCount     = 2
	queueCapacity   = 32
	maxThrottleKeys = 4096
)

type refreshJob struct {
	key, digest string
	source      seam.BillingSourceConfig
	window      reportWindow
}

type Host struct {
	book    *book
	sources func(context.Context) ([]seam.BillingSourceConfig, error)
	fetch   Fetcher
	log     *slog.Logger
	ctx     context.Context
	cancel  context.CancelFunc
	queue   chan refreshJob
	mu      sync.Mutex
	active  map[string]bool
	queued  map[string]time.Time
	closed  bool
	workers sync.WaitGroup
	close   sync.Once
}

func NewHost(lifetime context.Context, db *homes.Homes, sources func(context.Context) ([]seam.BillingSourceConfig, error), fetch Fetcher, log *slog.Logger) *Host {
	if lifetime == nil {
		lifetime = context.Background()
	}
	if log == nil {
		log = slog.Default()
	}
	var usageLog *usagelog.Log
	if db != nil {
		usageLog = db.Usage
	}
	ctx, cancel := context.WithCancel(lifetime)
	h := &Host{book: newBook(usageLog, log), sources: sources, fetch: fetch, log: log, ctx: ctx, cancel: cancel,
		queue: make(chan refreshJob, queueCapacity), active: map[string]bool{}, queued: map[string]time.Time{}}
	if usageLog != nil && sources != nil && fetch != nil {
		for i := 0; i < workerCount; i++ {
			h.workers.Add(1)
			go h.worker()
		}
	}
	return h
}

func (h *Host) Close() {
	if h == nil {
		return
	}
	h.close.Do(func() {
		h.mu.Lock()
		h.closed = true
		h.mu.Unlock()
		h.cancel()
		h.workers.Wait()
	})
}

// Summary answers one billing query. A query that arrives after shutdown
// began, or that fails because shutdown began under it (teardown closes the
// configuration authority), is refused as shutting_down (shutdownRefusal);
// any other failure keeps its own phase and cause.
func (h *Host) Summary(ctx context.Context, query seam.BillingQuery) (seam.BillingSummary, error) {
	if refusal := h.shutdownRefusal(nil); refusal != nil {
		return emptySummary(), refusal
	}
	out, err := h.summary(ctx, query)
	if err != nil {
		if refusal := h.shutdownRefusal(err); refusal != nil {
			return out, refusal
		}
	}
	return out, err
}

func emptySummary() seam.BillingSummary {
	return seam.BillingSummary{AsOf: time.Now().UTC(), State: "unavailable", Reason: "no_billing_evidence_source", Sources: []seam.BillingSourceView{}}
}

func (h *Host) summary(ctx context.Context, query seam.BillingQuery) (seam.BillingSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	out := emptySummary()
	if h == nil {
		return out, &ReadError{Phase: "host_unavailable"}
	}
	if h.book == nil {
		return out, &ReadError{Phase: "usage_log_unavailable"}
	}
	window, err := coverUTCDays(query.WindowStart, query.WindowEnd)
	if err != nil {
		return out, &ReadError{Phase: "window_resolution", Cause: err}
	}
	sourceConfigs := []seam.BillingSourceConfig{}
	if h.sources != nil {
		loaded, loadErr := h.sources(ctx)
		if loadErr != nil {
			return out, &ReadError{Phase: "configuration_read", Cause: loadErr}
		}
		sourceConfigs = cloneSources(loaded)
	}
	if len(sourceConfigs) == 0 {
		return out, nil
	}
	enabledCount, credentialCount, hasReport := 0, 0, false
	for _, source := range sourceConfigs {
		if err := ctx.Err(); err != nil {
			return out, &ReadError{Phase: "query_cancelled", Cause: err}
		}
		digest, digestErr := sourceDigest(source)
		if digestErr != nil {
			out.Sources = append(out.Sources, seam.BillingSourceView{Source: source, State: "unavailable", Reason: "invalid_source_config"})
			continue
		}
		keyPresent := envPresent(source.CredentialEnvironment)
		if source.Enabled {
			enabledCount++
			if keyPresent {
				credentialCount++
			}
		}
		snapshot, readErr := h.book.snapshot(source.ID, digest, formatTime(window.start), formatTime(window.end))
		if readErr != nil {
			return out, &ReadError{Phase: "source_snapshot_read", Cause: readErr}
		}
		active, full := false, false
		if source.Enabled && keyPresent && h.fetch != nil {
			job := refreshJob{key: refreshKey(source.ID, digest, window), digest: digest, source: source, window: window}
			active, full = h.schedule(job, snapshot.LastAttempt)
		}
		view, found := sourceView(source, snapshot, keyPresent, active, full)
		if found {
			hasReport = true
		}
		out.Sources = append(out.Sources, view)
	}
	if hasReport || (enabledCount > 0 && credentialCount > 0) {
		out.Reason = "provider_scope_not_attributed"
	}
	return out, nil
}

func (h *Host) schedule(job refreshJob, lastAttempt *time.Time) (active, full bool) {
	now := time.Now().UTC()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.ctx.Err() != nil {
		return false, false
	}
	for key, queuedAt := range h.queued {
		if !h.active[key] && now.Sub(queuedAt) >= refreshInterval {
			delete(h.queued, key)
		}
	}
	if h.active[job.key] {
		return true, false
	}
	if lastAttempt != nil && now.Sub(*lastAttempt) < refreshInterval {
		return false, false
	}
	if last, ok := h.queued[job.key]; ok && now.Sub(last) < refreshInterval {
		return false, false
	}
	if len(h.queued) >= maxThrottleKeys {
		return false, true
	}
	select {
	case h.queue <- job:
		h.active[job.key] = true
		h.queued[job.key] = now
		return true, false
	default:
		return false, true
	}
}

func (h *Host) worker() {
	defer h.workers.Done()
	for {
		select {
		case <-h.ctx.Done():
			return
		case job := <-h.queue:
			h.refresh(job)
			h.mu.Lock()
			delete(h.active, job.key)
			h.mu.Unlock()
		}
	}
}

func (h *Host) refresh(job refreshJob) {
	defer func() {
		if recover() != nil {
			h.log.Error("billing refresh recovered panic", "effect", "the refresh of this billing source failed and is recorded as a failure", "module", "billing", "source_id", job.source.ID, "source_digest", job.digest, "outcome", "failure")
			h.persistFailure(job, "provider_transport_unavailable")
		}
	}()
	if !envPresent(job.source.CredentialEnvironment) || h.ctx.Err() != nil {
		return
	}
	started := time.Now().UTC()
	fetchCtx, cancel := context.WithTimeout(h.ctx, refreshTimeout)
	defer cancel()
	report, err := h.fetch(fetchCtx, job.source, job.window.start, job.window.end)
	if h.ctx.Err() != nil {
		return
	}
	if err != nil {
		code := safeFailureCode(err)
		h.log.Warn("billing provider refresh failed", "effect", "this billing source shows no fresh usage report until a refresh succeeds", "module", "billing", "source_id", job.source.ID, "source_digest", job.digest, "cause", code)
		h.persistFailure(job, code)
		return
	}
	report, err = prepareReport(report, job.source, job.digest, job.window, time.Now().UTC())
	if err != nil {
		h.log.Warn("billing report rejected", "effect", "this billing source shows no fresh usage report until a refresh succeeds", "module", "billing", "source_id", job.source.ID, "source_digest", job.digest, "cause", "malformed_provider_report")
		h.persistFailure(job, "malformed_provider_report")
		return
	}
	if err := h.book.save(report); err != nil {
		h.log.Error("billing report persistence failed", "effect", "the fetched billing report was not kept", "module", "billing", "source_id", job.source.ID, "source_digest", job.digest, "cause", err.Error())
		return
	}
	h.log.Info("billing report retained", "module", "billing", "receipt", true, "source_id", job.source.ID,
		"source_digest", job.digest, "report_id", report.ID, "window_start", job.window.start,
		"window_end", job.window.end, "rows", len(report.Rows), "duration_ms", time.Since(started).Milliseconds())
}

func (h *Host) persistFailure(job refreshJob, code string) {
	h.book.fail(job.source.ID, job.digest, formatTime(job.window.start), formatTime(job.window.end), code, time.Now().UTC())
}
