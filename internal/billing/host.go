package billing

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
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
	db      *ledger.Ledger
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

func NewHost(lifetime context.Context, db *ledger.Ledger, sources func(context.Context) ([]seam.BillingSourceConfig, error), fetch Fetcher, log *slog.Logger) *Host {
	if lifetime == nil {
		lifetime = context.Background()
	}
	if log == nil {
		log = slog.Default()
	}
	ctx, cancel := context.WithCancel(lifetime)
	h := &Host{db: db, sources: sources, fetch: fetch, log: log, ctx: ctx, cancel: cancel,
		queue: make(chan refreshJob, queueCapacity), active: map[string]bool{}, queued: map[string]time.Time{}}
	if db != nil && sources != nil && fetch != nil {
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

func (h *Host) Summary(ctx context.Context, query seam.BillingQuery) (seam.BillingSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	out := seam.BillingSummary{AsOf: time.Now().UTC(), State: "unavailable", Reason: "no_billing_evidence_source", Sources: []seam.BillingSourceView{}}
	if h == nil {
		return out, &ReadError{Phase: "host_unavailable"}
	}
	if h.db == nil {
		return out, &ReadError{Phase: "ledger_unavailable"}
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
		active, full := false, false
		if source.Enabled && keyPresent && h.fetch != nil {
			snapshot, readErr := readSourceSnapshot(ctx, h.db, source.ID, digest, formatTime(window.start), formatTime(window.end))
			if readErr != nil {
				return out, &ReadError{Phase: "source_snapshot_read", Cause: readErr}
			}
			job := refreshJob{key: refreshKey(source.ID, digest, window), digest: digest, source: source, window: window}
			active, full = h.schedule(job, snapshot.LastAttempt)
		}
		view, found, viewErr := sourceView(ctx, h.db, source, digest, window, keyPresent, active, full)
		if viewErr != nil {
			return out, &ReadError{Phase: "source_projection", Cause: viewErr}
		}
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
			h.log.Warn("billing refresh recovered panic", "module", "billing", "source_id", job.source.ID, "source_digest", job.digest, "outcome", "failure")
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
		h.log.Warn("billing provider refresh failed", "module", "billing", "source_id", job.source.ID, "source_digest", job.digest, "cause", code)
		h.persistFailure(job, code)
		return
	}
	report, err = prepareReport(report, job.source, job.digest, job.window, time.Now().UTC())
	if err != nil {
		h.log.Warn("billing report rejected", "module", "billing", "source_id", job.source.ID, "source_digest", job.digest, "cause", "malformed_provider_report")
		h.persistFailure(job, "malformed_provider_report")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := saveReport(ctx, h.db, report); err != nil {
		h.log.Error("billing report persistence failed", "module", "billing", "source_id", job.source.ID, "source_digest", job.digest, "cause", "ledger_write_failed")
		return
	}
	h.log.Info("billing report retained", "module", "billing", "receipt", true, "source_id", job.source.ID,
		"source_digest", job.digest, "report_id", report.ID, "window_start", job.window.start,
		"window_end", job.window.end, "rows", len(report.Rows), "duration_ms", time.Since(started).Milliseconds())
}

func (h *Host) persistFailure(job refreshJob, code string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := saveFailure(ctx, h.db, job.source, job.digest, formatTime(job.window.start), formatTime(job.window.end), code, time.Now().UTC()); err != nil {
		h.log.Error("billing failure observation persistence failed", "module", "billing", "source_id", job.source.ID, "source_digest", job.digest, "cause", "ledger_write_failed")
	}
}
