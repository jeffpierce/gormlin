package runartifacts

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// readSource runs one inventory source read for a catalog snapshot. A failed
// read becomes a source_read_failed issue on the snapshot, which withholds the
// counts that source feeds and lets the Artifacts panel name the unread
// source; its cause is logged once per episode, and the next good read of the
// same source for the run logs the recovery.
func (s *Store) readSource(runID seam.OpaqueID, source string, out *catalogSnapshot, read func() error) {
	key := "source_unread:" + string(runID) + ":" + source
	if err := read(); err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: source, Code: "source_read_failed"})
		attrs := append([]any{"run_id", runID, "source", source, "decision", "list_marked_incomplete"}, errorAttrs(err)...)
		if review.IsLoading(err) {
			// A review load may outlast the 15-second wait; keep this source incomplete
			// without a second warning. A later load changes the review count and refreshes it.
			s.log.Debug("run artifact source waiting for review load", attrs...)
			return
		}
		s.warnOnTransition(key, "run artifact source unread", attrs...)
		return
	}
	s.noted.Recover(s.log, key, "run artifact source read again", "run_id", runID, "source", source)
}

// issueSummary names each source:code pair on a snapshot with its count, in
// first-seen order, so the snapshot log line says why a count was withheld.
func issueSummary(issues []seam.RunArtifactIssue) string {
	counts := map[string]int{}
	var order []string
	for _, issue := range issues {
		key := issue.Source + ":" + issue.Code
		if counts[key] == 0 {
			order = append(order, key)
		}
		counts[key]++
	}
	parts := make([]string, 0, len(order))
	for _, key := range order {
		parts = append(parts, fmt.Sprintf("%s=%d", key, counts[key]))
	}
	return strings.Join(parts, ",")
}
