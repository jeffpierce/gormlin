package onboardinglocal

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

type setupScanEntry struct {
	job      jobfiles.Job
	archived bool
	body     setupJobBody
}

// scanSetupJobs shows visit every setup job this process can read. Other
// kinds of job being written while the listing runs does not matter: each
// file is read whole, so a listing that only saw unrelated writes is complete.
// A scan that cannot finish answers from the last listing that did.
func (m *Manager) scanSetupJobs(ctx context.Context, visit func(jobfiles.Job, bool, setupJobBody) error) error {
	store, err := m.readSetupJobStore()
	if err != nil {
		return err
	}
	entries, err := m.readSetupEntries(ctx, store)
	if err != nil {
		return err
	}
	pending, valid := m.pendingSetupAdmissions()
	if !valid {
		m.log.Warn("onboarding setup scan ignored an inconsistent pending admission", "module", "onboarding.local", "cause_type", "admission_candidate_unresolved")
		pending = nil
	}
	seenPending := false
	for _, entry := range entries {
		if len(pending) != 0 && entry.job.ID == pending[0].ID {
			seenPending = true
		}
		if err := visit(entry.job, entry.archived, entry.body); err != nil {
			return err
		}
	}
	if len(pending) == 1 && !seenPending {
		// The admission's file has not landed; the list still shows it.
		body, err := decodeSetupJob(pending[0])
		if err != nil {
			m.log.Warn("onboarding setup scan skipped an unreadable pending admission", "module", "onboarding.local", "job_id", pending[0].ID, "error", err.Error())
			return nil
		}
		return visit(pending[0], false, body)
	}
	return nil
}

// readSetupEntries lists the retained setup jobs in one pass. Other kinds of
// job being written while the listing runs does not matter to it (the jobs
// store reports what it visited and fails only for a real read problem). A
// listing that does fail is answered from the last one that did not.
func (m *Manager) readSetupEntries(ctx context.Context, store *jobfiles.Store) ([]setupScanEntry, error) {
	entries, err := m.scanSetupOnce(ctx, store)
	if err == nil {
		m.setupGood.put("setup-scan", entries)
		return entries, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if last, ok := lastGoodSetupRead[[]setupScanEntry](&m.setupGood, "setup-scan"); ok {
		m.log.Warn("onboarding setup scan failed; showing the last listing", "module", "onboarding.local",
			"setup_jobs", len(last), "cause_type", "setup_scan_failed", "error", err.Error())
		return last, nil
	}
	m.log.Warn("onboarding setup scan failed and no earlier listing exists", "module", "onboarding.local",
		"cause_type", "setup_scan_failed", "error", err.Error())
	return nil, unavailableSetupStorage()
}

// scanSetupOnce makes one pass over the retained jobs.
func (m *Manager) scanSetupOnce(ctx context.Context, store *jobfiles.Store) (entries []setupScanEntry, err error) {
	_, _, err = store.ScanRetainedKind(ctx, SetupJobKind, func(entry jobfiles.RetainedEntry) error {
		if entry.Problem != "" || entry.Err != nil {
			m.log.Debug("onboarding setup scan skipped an unreadable retained entry", "module", "onboarding.local", "job_id", entry.ID, "problem", string(entry.Problem), "error", errText(entry.Err))
			return nil
		}
		if entry.Job.Kind != SetupJobKind {
			return nil
		}
		body, decodeErr := decodeSetupJob(entry.Job)
		if decodeErr != nil {
			m.log.Warn("onboarding setup scan skipped a setup job it cannot decode", "module", "onboarding.local", "job_id", entry.ID, "cause_type", "retained_setup_job_invalid", "error", decodeErr.Error())
			return nil
		}
		entries = append(entries, setupScanEntry{job: entry.Job, archived: entry.Archived, body: body})
		return nil
	})
	return entries, err
}
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func setupJobAfter(created time.Time, id string, before time.Time, beforeID string) bool {
	return created.After(before) || (created.Equal(before) && id > beforeID)
}
