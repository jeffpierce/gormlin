package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The record that settles a child assignment loaded at start, read from the
// assignment's own job file without reading retained transcript history.
const (
	RestartSettledPublication = "publication_settled"  // each result's parent wake was admitted and its accounting run
	RestartSettledAbandon     = "local_abandon"        // a result was a local abandon, which never reaches a parent
	RestartSettledQuiet       = "recorded_quiet"       // a result was recorded without a wake by the fan-in rule
	RestartSettledReview      = "left_for_review"      // a result was left for review by an earlier start
	RestartSettledAfterStop   = "stopped_after_result" // results settled, then a later Stop rewrote the job state
)

// Why an assignment loaded at start still needs restart work.
const (
	RestartLeftUnfinished     = "unfinished"      // the job was running or held when Gormlin stopped
	RestartLeftNoResult       = "no_result"       // the job ended without a captured result
	RestartLeftDeliveryOwed   = "delivery_owed"   // a captured result's publication or accounting is not settled
	RestartLeftRollover       = "rollover"        // the newest result handed off to a successor, or that is unreadable
	RestartLeftCapturePending = "capture_pending" // a capture of this child is still being reconciled
	RestartLeftUnreadable     = "unreadable"      // the assignment job could not be read
)

// RestartChildScan is what the start-up scan of child assignments found.
type RestartChildScan struct {
	Candidates []ChildRestartCandidate // only the assignments that still need restart work
	Examined   int                     // child assignments loaded from disk at start
	Settled    map[string]int          // settled from their own records, by the record that settled them
	Leftover   map[string]int          // still needing restart work, by why
}

// ScanRestartChildren examines every child assignment loaded at start. One
// whose work finished and whose results its parent already holds is settled
// from its job file and never becomes a candidate; the restart classification,
// which reads the whole retained history, runs only for the rest.
func (s *Store) ScanRestartChildren(ctx context.Context) (RestartChildScan, error) {
	out := RestartChildScan{Settled: map[string]int{}, Leftover: map[string]int{}}
	all, err := s.childRestartCandidates(true)
	if err != nil {
		return out, err
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		return out, err
	}
	st, err := s.children()
	if err != nil {
		return out, err
	}
	st.mu.Lock()
	boot := make([]seam.OpaqueID, 0, len(st.bootOrigins))
	for origin := range st.bootOrigins {
		if _, loaded := st.origins[origin]; loaded {
			boot = append(boot, origin)
		}
	}
	st.mu.Unlock()
	settled := make(map[seam.OpaqueID]bool, len(boot))
	for _, origin := range boot {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		out.Examined++
		evidence, left := s.restartSettledEvidence(ctx, root, origin)
		if left != "" {
			out.Leftover[left]++
			continue
		}
		settled[origin] = true
		out.Settled[evidence]++
	}
	for _, candidate := range all {
		if !settled[candidate.Origin] {
			out.Candidates = append(out.Candidates, candidate)
		}
	}
	return out, nil
}

// restartSettledEvidence names the record that settles a child loaded at
// start, or why it still needs restart work. A child is settled when its job
// ended with a captured result, that newest result did not hand off to a
// rollover successor (whose invocation could have been in flight), and every
// captured result's disposition is settled: nothing is owed to the parent.
func (s *Store) restartSettledEvidence(ctx context.Context, root string, origin seam.OpaqueID) (evidence, left string) {
	if checkPendingChildCaptureOrigin(root, origin) != nil {
		return "", RestartLeftCapturePending
	}
	job, archived, err := s.homes.Jobs.ReadRetained(string(origin))
	var rec childOriginRecord
	if err != nil || archived || job.Kind != childJobKind || json.Unmarshal(job.Body, &rec) != nil || rec.Admission.WorkOriginID != origin {
		return "", RestartLeftUnreadable
	}
	if !childJobStateFinished(job.State) {
		return "", RestartLeftUnfinished
	}
	latest := latestStateResult(rec.Results)
	if latest == nil {
		return "", RestartLeftNoResult
	}
	if latest.CloseoutRolloverCommandID != "" {
		return "", RestartLeftRollover
	}
	if _, rolled, rolloverErr := joinRolloverCommandBySource(ctx, latest.Source.OperationID); rolloverErr != nil || rolled {
		return "", RestartLeftRollover
	}
	evidence = RestartSettledPublication
	for _, obs := range rec.Results {
		found, ok := resultSettledEvidence(rec, obs)
		if !ok {
			return "", RestartLeftDeliveryOwed
		}
		if restartEvidenceRank[found] > restartEvidenceRank[evidence] {
			evidence = found
		}
	}
	if job.State != jobStateForOutcome(latest.Outcome) {
		evidence = RestartSettledAfterStop
	}
	return evidence, ""
}

var restartEvidenceRank = map[string]int{RestartSettledPublication: 0, RestartSettledAbandon: 1, RestartSettledQuiet: 2, RestartSettledReview: 3}

// resultSettledEvidence reads one captured result's durable disposition. A
// publication receipt without progress is a legacy record whose delivery
// only the parent's transcript can prove, so it is not settled here.
func resultSettledEvidence(rec childOriginRecord, obs seam.ChildResultObservation) (string, bool) {
	if obs.Source.Kind == childSourceNativeAbandon || obs.Source.Kind == childSourceOrdinaryAbandon {
		return RestartSettledAbandon, true
	}
	for _, p := range rec.PublicationProgress {
		if p.Publication.ResultID != obs.ResultID {
			continue
		}
		switch {
		case p.HookPending:
			return "", false
		case p.Phase == "settled":
			return RestartSettledPublication, true
		case p.Phase == "review":
			return RestartSettledReview, true
		}
		return "", false
	}
	for _, q := range rec.Quiet {
		if q.ResultID == obs.ResultID && !q.HookPending {
			return RestartSettledQuiet, true
		}
	}
	return "", false
}

// latestStateResult is the newest captured result that sets the job's state.
// An admission decision describes an earlier dispatch and never sets it.
func latestStateResult(results []seam.ChildResultObservation) *seam.ChildResultObservation {
	var latest *seam.ChildResultObservation
	for i := range results {
		if results[i].Source.Kind == childSourceAdmission {
			continue
		}
		if latest == nil || results[i].ResultSequence > latest.ResultSequence {
			latest = &results[i]
		}
	}
	return latest
}

// childJobStateFinished reports a child job state that only a captured result
// or a Stop writes: the child's work has ended.
func childJobStateFinished(state string) bool {
	return state == jobfiles.StateDone || state == jobfiles.StateFailed || state == jobfiles.StateCancelled
}

// childLoadedAtStart reports whether a child assignment was read from disk at
// start. Such a child has no invocation in this process and never gets one,
// so its assignment job is its whole record.
func (s *Store) childLoadedAtStart(origin seam.OpaqueID) bool {
	st, err := s.children()
	if err != nil {
		return false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	_, boot := st.bootOrigins[origin]
	return boot
}

// childFinishedAtStart reports a child loaded at start whose job had already
// ended. Nothing of it runs in this process, so there is nothing to stop.
func (s *Store) childFinishedAtStart(origin seam.OpaqueID) (string, bool) {
	if !s.childLoadedAtStart(origin) {
		return "", false
	}
	job, archived, err := s.homes.Jobs.ReadRetained(string(origin))
	if err != nil || archived || job.Kind != childJobKind {
		return "", false
	}
	return job.State, childJobStateFinished(job.State)
}
