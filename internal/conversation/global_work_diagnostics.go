package conversation

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// safeDependencyCause bounds and redacts a dependency's diagnostic summary.
// A multiline response or structured body is not an operator diagnostic.
func safeDependencyCause(err error) string {
	if err == nil {
		return "dependency unavailable"
	}
	raw := strings.SplitN(err.Error(), "\n", 2)[0]
	if i := strings.IndexAny(raw, "{<"); i >= 0 {
		raw = raw[:i] + "[content omitted]"
	}
	safe, _ := diag.RedactOperatorSummary(raw)
	safe = strings.TrimSpace(safe)
	if safe == "" {
		return "dependency unavailable"
	}
	if len(safe) > 512 {
		safe = safe[:512]
		for !utf8.ValidString(safe) {
			safe = safe[:len(safe)-1]
		}
		safe += "…"
	}
	return safe
}

func globalWorkIssueKey(issue seam.GlobalWorkIssue) string {
	if issue.AgentID == "" {
		return issue.Reader
	}
	return issue.Reader + ":" + string(issue.AgentID)
}

// Deduplicate the bounded set from this read. Only a positively checked source
// is reported recovered; an agent no longer requested is silently retired.
func (s *Store) noteGlobalWorkDependencies(issues []seam.GlobalWorkIssue, checked map[string]bool) {
	current := make(map[string]string, len(issues))
	closing := make(map[string]bool)
	for _, issue := range issues {
		key := globalWorkIssueKey(issue)
		if issue.Closing {
			closing[key] = true
			continue
		}
		current[key] = issue.Cause
	}
	s.globalWorkMu.Lock()
	defer s.globalWorkMu.Unlock()
	for _, issue := range issues {
		key := globalWorkIssueKey(issue)
		if issue.Closing {
			s.log.Debug("global work dependency cancelled by host shutdown", "module", "conversation", "reader", issue.Reader, "agent_id", safeLogID(issue.AgentID), "cause", issue.Cause, "lifecycle", "host_shutdown", "receipt", true)
			continue
		}
		if s.globalWorkFailures[key] != issue.Cause {
			s.log.Warn("global work dependency unavailable", "module", "conversation", "reader", issue.Reader, "agent_id", safeLogID(issue.AgentID), "cause", issue.Cause, "effect", "work snapshot is incomplete")
		}
	}
	for key, cause := range s.globalWorkFailures {
		if closing[key] {
			current[key] = cause
			continue
		}
		if checked[key] && current[key] == "" {
			s.log.Info("global work dependency recovered", "module", "conversation", "reader_identity", key)
		}
	}
	s.globalWorkFailures = current
}

func (s *Store) logGlobalWorkObservation(operations, running, holds, unobserved, jobsUnobserved int) {
	key := fmt.Sprintf("%d:%d:%d:%d:%d", operations, running, holds, unobserved, jobsUnobserved)
	s.globalWorkMu.Lock()
	if key == s.globalWorkDiagnostic {
		s.globalWorkMu.Unlock()
		return
	}
	s.globalWorkDiagnostic = key
	s.globalWorkMu.Unlock()
	s.log.Debug("global work activity observed", "module", "conversation", "source", "in_process_owners", "operations", operations, "running", running, "holds", holds, "unobserved", unobserved, "job_unobserved", jobsUnobserved)
}
