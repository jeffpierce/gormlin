package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) readCommandJobActivity(ctx context.Context) seam.CommandJobActivitySnapshot {
	if s.commandJobActivity == nil {
		return seam.CommandJobActivitySnapshot{ObservedAt: time.Now().UTC()}
	}
	snapshot, err := s.commandJobActivity.ReadActiveCommandJobs(ctx)
	if err != nil {
		return seam.CommandJobActivitySnapshot{ObservedAt: time.Now().UTC()}
	}
	return snapshot
}

func (s *Store) observeCommandJobs(ctx context.Context, activity seam.CommandJobActivitySnapshot) (running, holds, uncertain int, err error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT state,record_json FROM command_jobs
		WHERE state IN('accepted','starting','running') ORDER BY created_at,job_id LIMIT ?`, maxGlobalWorkCandidates+1)
	if err != nil {
		return 0, 0, 0, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		if count > maxGlobalWorkCandidates {
			return 0, 0, 0, fmt.Errorf("global work command-job read exceeded bound %d", maxGlobalWorkCandidates)
		}
		var state, raw string
		if err := rows.Scan(&state, &raw); err != nil {
			return 0, 0, 0, err
		}
		var record seam.JobRecord
		if err := json.Unmarshal([]byte(raw), &record); err != nil {
			return 0, 0, 0, fmt.Errorf("global work command-job record is invalid: %w", err)
		}
		var live *seam.CommandJobActivity
		for i := range activity.Jobs {
			item := &activity.Jobs[i]
			if item.JobTarget == record.JobTarget {
				live = item
				break
			}
		}
		if !activity.Available || activity.Closing || activity.Truncated || live == nil ||
			live.Owner != record.Owner || live.PrincipalID != record.Producer.PrincipalID ||
			live.HostID != record.Producer.HostID || live.OperationID != record.Producer.OperationID ||
			live.StandingAgentID != record.Producer.StandingAgentID || live.ConversationID != record.Producer.ConversationID {
			uncertain++
			continue
		}
		if live.ProcessComplete || live.Shutdown {
			uncertain++
		} else {
			running++
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, 0, err
	}
	return running, holds, uncertain, nil
}
