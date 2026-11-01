package conversation

import "fmt"

func (s *Store) logGlobalWorkObservation(candidates, running, holds, unobserved, jobsUnobserved int) {
	key := fmt.Sprintf("%d:%d:%d:%d:%d", candidates, running, holds, unobserved, jobsUnobserved)
	s.globalWorkMu.Lock()
	if key == s.globalWorkDiagnostic {
		s.globalWorkMu.Unlock()
		return
	}
	s.globalWorkDiagnostic = key
	s.globalWorkMu.Unlock()
	s.log.Debug("global work activity observed", "module", "conversation", "diagnostic", "retained_dispatch_qualification", "candidates", candidates, "running", running, "holds", holds, "unobserved", unobserved, "job_unobserved", jobsUnobserved)
}
