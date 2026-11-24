package dag

import "github.com/jeffpierce/gormlin/internal/jobfiles"

// matchEnvelope makes a loaded run's jobs envelope agree with its run doc. The
// run doc is the authority for a DAG run's state, so an envelope that says
// something else (a file stamped interrupted by an older boot pass, or a write
// that landed on one side only) is rewritten from the doc.
func (s *Store) matchEnvelope(r *runDoc, env jobfiles.Job, notices *[]func()) {
	want := envelopeState(r)
	cause := runCause(r, want)
	if env.State == want && env.Cause == cause {
		return
	}
	if _, err := s.persistExactRun(env, r, notices, false); err != nil {
		cause := err.Error()
		*notices = append(*notices, func() {
			s.log.Warn("dag run envelope not repaired", "module", "dag", "run_id", r.RunID, "envelope_state", env.State, "run_state", want,
				"error", cause, "effect", "the saved run envelope requires verification before it can be used")
		})
		return
	}
	*notices = append(*notices, func() {
		s.log.Info("dag run envelope matched to run doc", "module", "dag", "receipt", true, "run_id", r.RunID,
			"old_envelope_state", env.State, "new_envelope_state", want, "cause", cause)
	})
}
