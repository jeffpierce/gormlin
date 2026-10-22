package jobs

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func loadWaiterOptional(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, target seam.JobTarget) (seam.JobWaiter, bool, error) {
	var raw string
	if err := tx.QueryRow(ctx, `SELECT waiter_json FROM command_job_waiters WHERE job_id=? AND job_attempt_id=?`, target.JobID, target.JobAttemptID).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return seam.JobWaiter{}, false, nil
		}
		return seam.JobWaiter{}, false, safeDBError("read settlement waiter", err)
	}
	var waiter seam.JobWaiter
	if err := decode(raw, &waiter); err != nil {
		return seam.JobWaiter{}, false, safeDBError("decode settlement waiter", err)
	}
	return waiter, true, nil
}

func settleForeground(ctx context.Context, tx *ledger.WriteTx, record seam.JobRecord) error {
	waiter, found, err := loadWaiterOptional(ctx, tx, record.JobTarget)
	if err != nil || !found {
		return err
	}
	if waiter.State == seam.JobWaiterTerminal {
		return nil
	}
	if waiter.State != seam.JobWaiterAttached && waiter.State != seam.JobWaiterTransferred {
		return jobErr(seam.CodeJobInvalid, "settlement waiter state is invalid")
	}
	terminalAt := record.UpdatedAt
	waiter.State, waiter.TerminalAt = seam.JobWaiterTerminal, terminalAt
	waiter.Revision++
	if err = putWaiter(ctx, tx, waiter); err != nil {
		return err
	}
	if waiter.TransferCommandID == "" {
		return nil
	}
	result := seam.JobTerminalResult{SchemaVersion: seam.JobTerminalResultSchema, Source: record.JobTarget, SourceReceiptID: record.ReceiptID, WaiterID: waiter.WaiterID, Parent: waiter.Parent, Outcome: record.Outcome, ReasonCode: record.ReasonCode, Exit: cloneExit(record.Exit), ObservedAt: terminalAt}
	return insertResultOutbox(ctx, tx, result, terminalAt)
}

func insertResultOutbox(ctx context.Context, tx *ledger.WriteTx, result seam.JobTerminalResult, created time.Time) error {
	resultRaw, err := encode(result)
	if err != nil {
		return safeDBError("encode terminal job result", err)
	}
	resultID := seam.NewOpaqueID()
	_, err = tx.Exec(ctx, `INSERT INTO command_job_result_outbox(result_id,job_id,job_attempt_id,waiter_id,revision,result_json,state,reason_code,publication_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, resultID, result.Source.JobID, result.Source.JobAttemptID, result.WaiterID, 1, resultRaw, seam.JobResultPending, "", "", created.UTC().Format(time.RFC3339Nano), created.UTC().Format(time.RFC3339Nano))
	return safeDBError("persist terminal job result", err)
}
