package dag

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/conversation"
)

func preparedAdmissionDescription(summary conversation.PreparedAgentRecovery) string {
	const prefix = "The original prepared-agent admission failed; the attempt and worktree remain held. "
	if !summary.Known {
		return prefix + "The original failure is unclassified. Check the attempt and its worktree before retrying."
	}
	if summary.Duplicate != nil {
		ids := make([]string, 0, summary.Duplicate.Count)
		for i := 0; i < summary.Duplicate.Count; i++ {
			ids = append(ids, fmt.Sprintf("#%d", summary.Duplicate.EntryIDs[i]))
		}
		more := ""
		if summary.Truncated {
			more = "; remaining IDs omitted"
		}
		return fmt.Sprintf("%sStanding-agent definition has %d duplicate entries (%s%s).", prefix, summary.Duplicate.Total, strings.Join(ids, ", "), more)
	}
	if summary.Cause != "" {
		return prefix + "Failure classification: " + summary.Cause + ". Original details were omitted."
	}
	return prefix + "Failure classification: " + summary.Kind + "."
}
