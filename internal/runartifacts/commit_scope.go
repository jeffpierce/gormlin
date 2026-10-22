package runartifacts

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type commitScopeFact struct {
	Decision       string        `json:"decision"`
	Commit         string        `json:"commit"`
	Repository     string        `json:"repository"`
	Selector       string        `json:"reflog_selector,omitempty"`
	Action         string        `json:"reflog_action,omitempty"`
	ReflogAt       time.Time     `json:"reflog_at,omitempty"`
	RunStartedAt   time.Time     `json:"run_started_at,omitempty"`
	ObservedAt     time.Time     `json:"observed_at"`
	OperationID    seam.OpaqueID `json:"operation_id"`
	TaskID         seam.OpaqueID `json:"task_id,omitempty"`
	AttemptID      seam.OpaqueID `json:"attempt_id,omitempty"`
	ObservationErr string        `json:"observation_error,omitempty"`
}

func (s *Store) observeCommitScope(ctx context.Context, caller seam.RunArtifactCaller, repository, commit string) string {
	fact := commitScopeFact{Decision: "unobserved", Commit: commit, Repository: repository, ObservedAt: time.Now().UTC(), OperationID: caller.OperationID, TaskID: caller.TaskID, AttemptID: caller.AttemptID}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		fact.ObservationErr = "ledger_read"
		return encodeCommitScope(fact)
	}
	var started string
	err = tx.QueryRow(ctx, `SELECT created_at FROM dag_runs WHERE run_id=?`, string(caller.RunID)).Scan(&started)
	if closeErr := tx.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		fact.ObservationErr = "run_interval"
		return encodeCommitScope(fact)
	}
	fact.RunStartedAt, err = time.Parse(time.RFC3339Nano, started)
	if err != nil {
		fact.ObservationErr = "run_interval"
		return encodeCommitScope(fact)
	}
	reflog, err := git(ctx, repository, "reflog", "--all", "--max-count=10000", "--date=unix", "--format=%H%x00%gs%x00%gD")
	if err != nil {
		fact.ObservationErr = "reflog_read"
		return encodeCommitScope(fact)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(reflog)), "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\x00")
		if len(fields) != 3 || strings.TrimSpace(fields[0]) != commit || !commitCreationAction(fields[1]) {
			continue
		}
		unix, ok := reflogSelectorUnix(fields[2])
		if !ok {
			continue
		}
		occurred := time.Unix(unix, 0).UTC()
		if occurred.Before(fact.RunStartedAt.Truncate(time.Second)) || occurred.After(fact.ObservedAt.Truncate(time.Second)) {
			continue
		}
		fact.Decision, fact.Selector, fact.Action, fact.ReflogAt = "confirmed", fields[2], fields[1], occurred
		break
	}
	return encodeCommitScope(fact)
}

func commitCreationAction(action string) bool {
	return strings.HasPrefix(action, "commit: ") || strings.HasPrefix(action, "commit (initial): ") ||
		strings.HasPrefix(action, "commit (amend): ") || strings.HasPrefix(action, "commit (merge): ")
}

func reflogSelectorUnix(selector string) (int64, bool) {
	start := strings.LastIndex(selector, "@{")
	if start < 0 || !strings.HasSuffix(selector, "}") {
		return 0, false
	}
	value, err := strconv.ParseInt(selector[start+2:len(selector)-1], 10, 64)
	return value, err == nil
}

func encodeCommitScope(fact commitScopeFact) string {
	raw, err := json.Marshal(fact)
	if err != nil {
		return fmt.Sprintf(`{"decision":"unobserved","observation_error":"encode"}`)
	}
	return string(raw)
}

func confirmedCommitScope(raw string, commit string) (commitScopeFact, bool) {
	var fact commitScopeFact
	if json.Unmarshal([]byte(raw), &fact) != nil || fact.Decision != "confirmed" || fact.Commit != commit || fact.ReflogAt.IsZero() || fact.RunStartedAt.IsZero() || fact.ReflogAt.Before(fact.RunStartedAt.Truncate(time.Second)) || fact.ReflogAt.After(fact.ObservedAt.Truncate(time.Second)) || !commitCreationAction(fact.Action) {
		return commitScopeFact{}, false
	}
	return fact, true
}
