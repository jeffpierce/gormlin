package conversation

import "fmt"

func (s *Store) logGlobalWorkObservation(candidates, running, holds, uncertain, jobsUncertain int) {
	key := fmt.Sprintf("%d:%d:%d:%d:%d", candidates, running, holds, uncertain, jobsUncertain)
	s.globalWorkMu.Lock()
	if key == s.globalWorkDiagnostic {
		s.globalWorkMu.Unlock()
		return
	}
	s.globalWorkDiagnostic = key
	s.globalWorkMu.Unlock()
	s.log.Debug("global work activity observed", "module", "conversation", "diagnostic", "retained_dispatch_qualification", "candidates", candidates, "running", running, "holds", holds, "uncertain", uncertain, "job_uncertain", jobsUncertain)
}
