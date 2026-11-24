package dag

import (
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// settleStoppedAtLoad applies the Stop rule to a run saved before the rule
// settled held tasks: a run whose Stop is recorded but whose tasks still sit
// held or waiting with no live attempt ends at load instead of reading as
// stopping forever. It returns the run the registry keeps and whether that run
// was saved here; a saved run's envelope already follows its doc.
func (s *Store) settleStoppedAtLoad(r *runDoc, expected jobfiles.Job, notices *[]func()) (*runDoc, bool) {
	if !r.StopRequested || terminalGoalDAGRun(r.State) {
		return r, false
	}
	c, err := cloneRun(r)
	if err != nil {
		cause := err.Error()
		*notices = append(*notices, func() {
			s.log.Warn("dag stopped run not settled at load", "module", "dag", "run_id", r.RunID, "error", cause,
				"effect", "the run keeps its saved state; the next stop or the next pass over the run settles it")
		})
		return r, false
	}
	reasons := settleStoppedTasks(c)
	stateChanged := refreshRunState(c)
	if len(reasons) == 0 && !stateChanged {
		return r, false
	}
	c.touch()
	if _, err := s.persistExactRun(expected, c, notices, false); err != nil {
		cause := err.Error()
		*notices = append(*notices, func() {
			s.log.Warn("dag stopped run not settled at load", "module", "dag", "run_id", r.RunID, "error", cause,
				"effect", "the settled run was not saved; it keeps its saved state; the next stop or the next pass over the run settles it")
		})
		return r, false
	}
	from, to, why := r.State, c.State, distinctReasons(reasons)
	*notices = append(*notices, func() {
		s.log.Info("dag stopped run settled at load", "module", "dag", "receipt", true, "run_id", c.RunID,
			"tasks_cancelled", len(reasons), "reason", why, "old_state", from, "new_state", to,
			"effect", "tasks with no live attempt are cancelled; the run is stopping only while a live attempt remains")
	})
	return c, true
}

// distinctReasons joins the different reasons once each, in a stable order.
func distinctReasons(reasons []string) string {
	seen := map[string]bool{}
	var out []string
	for _, r := range reasons {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}
