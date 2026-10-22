package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	wakePendingAbortTrigger = "childcanary_abort_pending_wake"
	wakeFrameAbortTrigger   = "childcanary_abort_work_frame"
	wakeAbortCause          = "childcanary exact wake persistence fault"
)

func installWakeTrigger(ctx context.Context, l *ledger.Ledger, name, table, when string) error {
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	sql := `CREATE TRIGGER ` + name + ` BEFORE INSERT ON ` + table + ` WHEN ` + when + ` BEGIN SELECT RAISE(ABORT, '` + wakeAbortCause + `'); END`
	if _, err := tx.Exec(ctx, sql); err != nil {
		return err
	}
	return tx.Commit()
}

func removeWakeTrigger(ctx context.Context, l *ledger.Ledger, name string) error {
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ctx, `DROP TRIGGER IF EXISTS `+name); err != nil {
		return err
	}
	return tx.Commit()
}

func witnessWakeRollback(ctx context.Context, p *profile, producer *conversation.WorkProducer, command seam.WakeCreateCommand) error {
	before, err := wakeCounts(ctx, p)
	if err != nil {
		return err
	}
	if err := installWakeTrigger(ctx, p.ledger, wakePendingAbortTrigger, "pending_wakes", "1"); err != nil {
		return err
	}
	callErr := func() error { _, e := p.store.AdmitWake(ctx, producer, command); return e }()
	if err := removeWakeTrigger(ctx, p.ledger, wakePendingAbortTrigger); err != nil {
		return err
	}
	if callErr == nil || !strings.Contains(callErr.Error(), wakeAbortCause) {
		return fmt.Errorf("pending wake fault did not retain exact cause: %v", callErr)
	}
	after, err := wakeCounts(ctx, p)
	if err != nil {
		return err
	}
	if after != before {
		return fmt.Errorf("pending wake fault changed durable counts: before=%+v after=%+v", before, after)
	}
	return nil
}

func witnessWakeRollbackFrame(ctx context.Context, p *profile, producer *conversation.WorkProducer, command seam.WakeCreateCommand) error {
	before, err := wakeCounts(ctx, p)
	if err != nil {
		return err
	}
	if err := installWakeTrigger(ctx, p.ledger, wakeFrameAbortTrigger, "conversation_frames", "NEW.event_key='work.queued'"); err != nil {
		return err
	}
	callErr := func() error { _, e := p.store.AdmitWake(ctx, producer, command); return e }()
	if err := removeWakeTrigger(ctx, p.ledger, wakeFrameAbortTrigger); err != nil {
		return err
	}
	if callErr == nil || !strings.Contains(callErr.Error(), wakeAbortCause) {
		return fmt.Errorf("frame fault did not retain exact cause: %v", callErr)
	}
	after, err := wakeCounts(ctx, p)
	if err != nil {
		return err
	}
	if after != before {
		return fmt.Errorf("frame fault changed durable counts: before=%+v after=%+v", before, after)
	}
	return nil
}

type wakeCount struct{ Origins, Pending, Frames, FrameOwners, Deliveries int }

func wakeCounts(ctx context.Context, p *profile) (wakeCount, error) {
	var out wakeCount
	tx, err := p.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM work_origins), (SELECT count(*) FROM pending_wakes), (SELECT count(*) FROM conversation_frames), (SELECT count(*) FROM conversation_frame_operations), (SELECT count(*) FROM frame_deliveries)`).Scan(&out.Origins, &out.Pending, &out.Frames, &out.FrameOwners, &out.Deliveries); err != nil {
		return out, err
	}
	return out, nil
}
