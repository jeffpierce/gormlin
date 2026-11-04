package billing

import (
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

// maxRetainedReports bounds the reports held in memory; the usage log keeps
// every report on disk, and reaching the bound is logged, not silent.
const maxRetainedReports = 256

type sourceSnapshot struct {
	Report      *seam.BillingReport
	LastAttempt *time.Time
	LastState   string
	LastReason  string
}

type attemptNote struct {
	at            time.Time
	state, reason string
}

// book is the in-memory view of billing reports (lines of the usage log) and
// of the last refresh attempt per source window (which ends with the process).
type book struct {
	log      *usagelog.Log
	slog     *slog.Logger
	mu       sync.Mutex
	byID     map[seam.OpaqueID]seam.BillingReport
	order    []seam.OpaqueID
	latest   map[string]seam.OpaqueID
	attempts map[string]attemptNote
}

func newBook(log *usagelog.Log, logger *slog.Logger) *book {
	b := &book{log: log, slog: logger, byID: map[seam.OpaqueID]seam.BillingReport{},
		latest: map[string]seam.OpaqueID{}, attempts: map[string]attemptNote{}}
	log.Replay(func(line usagelog.Line) {
		if line.Kind == usagelog.KindBilling && line.Billing != nil {
			b.retain(*line.Billing)
		}
	})
	logger.Info("billing: reports loaded", "module", "billing", "reports", len(b.byID))
	return b
}

func windowKey(sourceID, digest, start, end string) string {
	return sourceID + "\x00" + digest + "\x00" + start + "\x00" + end
}

func reportKey(r seam.BillingReport) string {
	return windowKey(r.Source.ID, r.SourceDigest, formatTime(r.WindowStart), formatTime(r.WindowEnd))
}

// retain holds report in memory as the newest for its window. Caller holds
// no lock during replay; save takes b.mu.
func (b *book) retain(report seam.BillingReport) {
	b.byID[report.ID] = report
	b.order = append(b.order, report.ID)
	b.latest[reportKey(report)] = report.ID
	if excess := len(b.order) - maxRetainedReports; excess > 0 {
		newest := b.latestIDs()
		kept := b.order[:0]
		for _, id := range b.order {
			if excess > 0 && !newest[id] {
				delete(b.byID, id)
				excess--
				b.slog.Debug("billing: older report dropped from memory", "module", "billing", "report_id", id,
					"bound", maxRetainedReports, "decision", "dropped_from_memory_kept_on_disk")
				continue
			}
			kept = append(kept, id)
		}
		b.order = kept
	}
}

func (b *book) latestIDs() map[seam.OpaqueID]bool {
	out := make(map[seam.OpaqueID]bool, len(b.latest))
	for _, id := range b.latest {
		out[id] = true
	}
	return out
}

func (b *book) snapshot(sourceID, digest, start, end string) (sourceSnapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out sourceSnapshot
	key := windowKey(sourceID, digest, start, end)
	if id, ok := b.latest[key]; ok {
		report := b.byID[id]
		report.Rows, report.RowsOmitted = []seam.BillingRow{}, true
		if report.Totals == nil || report.PageSHA256 == nil {
			return out, errors.New("retained billing report has missing arrays")
		}
		out.Report = &report
	}
	if note, ok := b.attempts[key]; ok {
		at := note.at
		out.LastAttempt, out.LastState, out.LastReason = &at, note.state, note.reason
	}
	return out, nil
}

// save appends the report to the usage log, then makes it the newest in
// memory. A fetch that returns the same provider pages and totals as the
// newest report is not written again; the attempt is still noted.
func (b *book) save(report seam.BillingReport) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := reportKey(report)
	if id, ok := b.latest[key]; ok {
		prior := b.byID[id]
		if prior.ObservedOrganizationID == "" || report.ObservedOrganizationID == "" ||
			prior.ObservedOrganizationID == report.ObservedOrganizationID {
			report.PreviousReportID = prior.ID
			if sameContent(prior, report) {
				b.attempts[key] = attemptNote{at: report.ObservedAt, state: "success"}
				b.slog.Info("billing: report unchanged", "module", "billing", "source_id", report.Source.ID,
					"report_id", prior.ID, "decision", "not_written")
				return nil
			}
		}
	}
	if err := b.log.Append(usagelog.Line{Kind: usagelog.KindBilling, At: report.ObservedAt, Billing: &report}); err != nil {
		return err
	}
	b.retain(report)
	b.attempts[key] = attemptNote{at: report.ObservedAt, state: "success"}
	b.slog.Info("billing: report written", "module", "billing", "source_id", report.Source.ID, "report_id", report.ID,
		"path", usagelog.Path(report.ObservedAt), "decision", "written")
	return nil
}

func sameContent(a, b seam.BillingReport) bool {
	if len(a.PageSHA256) != len(b.PageSHA256) {
		return false
	}
	for i := range a.PageSHA256 {
		if a.PageSHA256[i] != b.PageSHA256[i] {
			return false
		}
	}
	return a.RowCount == b.RowCount
}

func (b *book) fail(sourceID, digest, start, end, reason string, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.attempts[windowKey(sourceID, digest, start, end)] = attemptNote{at: at, state: "failure", reason: reason}
}

func (b *book) report(id seam.OpaqueID) (seam.BillingReport, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	report, ok := b.byID[id]
	return report, ok
}

func formatTime(value time.Time) string { return value.UTC().Format(time.RFC3339Nano) }
