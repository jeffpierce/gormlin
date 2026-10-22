package jobs

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const jobColumns = `job_id,job_attempt_id,principal_id,host_id,request_digest,producer_json,record_json,state,outcome,control_revision,created_at,updated_at`

func (s *Store) List(ctx context.Context, query seam.JobListQuery) (seam.JobList, error) {
	if query.PrincipalID == "" || (query.HostID == "") == (query.OwnerMachineID == "") {
		return seam.JobList{}, jobErr(seam.CodeJobInvalid, "job list requires principal and exactly one host or owner-machine scope")
	}
	limit := query.Limit
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return seam.JobList{}, jobErr(seam.CodeJobInvalid, "job list limit is outside the bounded range")
	}
	tx, err := s.read(ctx)
	if err != nil {
		return seam.JobList{}, safeDBError("begin job list", err)
	}
	defer tx.Close()
	args := []any{query.PrincipalID, query.HostID}
	where := "principal_id=? AND host_id=?"
	if query.OwnerMachineID != "" {
		where = "principal_id=? AND json_extract(record_json,'$.owner.machine_id')=?"
		args[1] = query.OwnerMachineID
	}
	if query.BeforeJobID != "" {
		var created string
		cursorArgs := append(append([]any{}, args...), query.BeforeJobID)
		if err = tx.QueryRow(ctx, `SELECT created_at FROM command_jobs WHERE `+where+` AND job_id=?`, cursorArgs...).Scan(&created); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return seam.JobList{}, jobErr(seam.CodeJobMissing, "job list cursor was not found")
			}
			return seam.JobList{}, safeDBError("lookup job cursor", err)
		}
		where += " AND (created_at < ? OR (created_at = ? AND job_id < ?))"
		args = append(args, created, created, query.BeforeJobID)
	}
	args = append(args, limit+1)
	rows, err := tx.Query(ctx, `SELECT `+jobColumns+` FROM command_jobs WHERE `+where+` ORDER BY created_at DESC, job_id DESC LIMIT ?`, args...)
	if err != nil {
		return seam.JobList{}, safeDBError("query jobs", err)
	}
	defer rows.Close()
	jobs := make([]seam.JobRecord, 0, limit)
	for rows.Next() {
		record, scanErr := scanJob(rows)
		if scanErr != nil {
			return seam.JobList{}, scanErr
		}
		jobs = append(jobs, record)
	}
	if err = rows.Err(); err != nil {
		return seam.JobList{}, safeDBError("read jobs", err)
	}
	result := seam.JobList{Jobs: jobs}
	if len(jobs) > limit {
		result.Jobs = jobs[:limit]
		result.NextCursor = result.Jobs[len(result.Jobs)-1].JobID
	}
	return result, nil
}

func (s *Store) Active(ctx context.Context) ([]seam.JobRecord, error) {
	tx, err := s.read(ctx)
	if err != nil {
		return nil, safeDBError("begin active jobs read", err)
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT `+jobColumns+` FROM command_jobs WHERE state IN ('accepted','starting','running') ORDER BY created_at ASC, job_id ASC`)
	if err != nil {
		return nil, safeDBError("query active jobs", err)
	}
	defer rows.Close()
	jobs := make([]seam.JobRecord, 0)
	for rows.Next() {
		record, scanErr := scanJob(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		jobs = append(jobs, record)
	}
	if err = rows.Err(); err != nil {
		return nil, safeDBError("read active jobs", err)
	}
	return jobs, nil
}
