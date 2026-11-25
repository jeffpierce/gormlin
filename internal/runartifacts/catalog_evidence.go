package runartifacts

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// currentEvidence returns the run's evidence part: the cached one when nothing
// it was built from has changed (catalog_parts.go says what does), else a new one.
func (s *Store) currentEvidence(ctx context.Context, run seam.OpaqueID, principal string, prior *evidencePart, refresh bool, trace *catalogTrace) *evidencePart {
	s.loadEvidenceRecords() // a finished run's exports from an earlier start
	generation := s.evidenceGeneration(run)
	started := time.Now()
	logs, logErr := s.sources.LogExports(ctx, principal, run)
	logPrint := logExportsPrint(logs, logErr)
	trace.stage("log_exports", started)
	stamp := s.jobsStamp()
	var jobs []seam.JobRecord
	var jobsErr error
	var jobsPrinted string
	if prior != nil && stamp != "" && stamp == prior.jobsStamp {
		jobs, jobsErr, jobsPrinted = prior.jobs, prior.jobsErr, prior.jobsPrint
	} else {
		started = time.Now()
		jobs, jobsErr = s.runJobs(ctx, run)
		jobsPrinted = jobsPrint(jobs, jobsErr)
		trace.stage("command_jobs", started)
	}
	reason := ""
	switch {
	case prior == nil:
		reason = "first_read"
	case refresh:
		reason = "refresh"
	case generation != prior.generation:
		reason = "evidence"
	case logPrint != prior.logs:
		reason = "log_exports"
	case jobsPrinted != prior.jobsPrint:
		reason = "command_jobs"
	}
	if reason == "" {
		kept := *prior
		kept.jobsStamp = stamp
		return &kept
	}
	trace.evidence = "rebuilt:" + reason
	started = time.Now()
	s.stats.evidenceBuilds.Add(1)
	out := catalogSnapshot{Files: []seam.RunArtifactFile{}, Resources: []seam.RunArtifactResource{}, OpenReceipts: []seam.RunArtifactsOpenReceipt{}, Issues: []seam.RunArtifactIssue{}}
	out.Issues = append(out.Issues, s.transcriptIssues(run)...)
	s.readSource(run, "dag_logs", &out, func() error { return s.logExportFiles(logs, logErr, run, &out) })
	s.readSource(run, "job_output", &out, func() error { return s.jobOutputFiles(jobs, jobsErr, run, principal, &out) })
	s.readSource(run, "transcripts", &out, func() error { return s.readTranscriptExports(ctx, run, principal, &out) })
	s.readSource(run, "open_actions", &out, func() error { return s.readOpenReceipts(ctx, run, principal, &out) })
	trace.stage("evidence_files", started)
	return &evidencePart{version: s.cache.nextVersion(), files: out.Files, resources: out.Resources, receipts: out.OpenReceipts, issues: out.Issues,
		generation: generation, logs: logPrint, jobsStamp: stamp, jobsPrint: jobsPrinted, jobs: jobs, jobsErr: jobsErr}
}

func (s *Store) runJobs(ctx context.Context, run seam.OpaqueID) ([]seam.JobRecord, error) {
	if s.jobs == nil {
		return nil, errors.New("run artifacts: command jobs are not connected")
	}
	return s.jobs.JobsForRun(ctx, run)
}
