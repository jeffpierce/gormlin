package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const abortTrigger = "childcanary_abort_work_origin"

func installAbortTrigger(ctx context.Context, l *ledger.Ledger) error {
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(ctx, `CREATE TRIGGER `+abortTrigger+` BEFORE INSERT ON work_origins BEGIN SELECT RAISE(ABORT, 'childcanary atomic rollback witness'); END`); err != nil {
		return err
	}
	return tx.Commit()
}

func removeAbortTrigger(ctx context.Context, l *ledger.Ledger) error {
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(ctx, `DROP TRIGGER IF EXISTS `+abortTrigger); err != nil {
		return err
	}
	return tx.Commit()
}

func witnessAtomicRollback(ctx context.Context, p *profile, producer *conversation.WorkProducer, command seam.ChildCreateCommand, wantCatalogRevision int64) error {
	before, err := p.store.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 100})
	if err != nil {
		return err
	}
	beforeRows, err := rowCounts(ctx, p)
	if err != nil {
		return err
	}
	if err := installAbortTrigger(ctx, p.ledger); err != nil {
		return fmt.Errorf("install isolated rollback trigger: %w", err)
	}
	admissionErr := func() error {
		_, err := p.store.AdmitChild(ctx, producer, command)
		if err == nil {
			return errors.New("triggered admission unexpectedly accepted")
		}
		if !strings.Contains(err.Error(), "childcanary atomic rollback witness") {
			return fmt.Errorf("admission did not reach the injected final write: %w", err)
		}
		return nil
	}()
	if err := removeAbortTrigger(ctx, p.ledger); err != nil {
		return fmt.Errorf("remove isolated rollback trigger: %w", err)
	}
	if admissionErr != nil {
		return admissionErr
	}
	after, err := p.store.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 100})
	if err != nil {
		return err
	}
	if after.Revision != before.Revision || after.StandingRoute != before.StandingRoute || len(after.Conversations) != len(before.Conversations) {
		return fmt.Errorf("atomic refusal changed typed catalog: revision %d/%d conversations %d/%d", before.Revision, after.Revision, len(before.Conversations), len(after.Conversations))
	}
	if wantCatalogRevision > 0 && after.Revision != before.Revision {
		return errors.New("atomic refusal changed catalog revision")
	}
	afterRows, err := rowCounts(ctx, p)
	if err != nil {
		return err
	}
	if afterRows != beforeRows {
		return fmt.Errorf("atomic refusal changed durable row counts: before=%+v after=%+v", beforeRows, afterRows)
	}
	return nil
}

type rowCount struct {
	Origins, Attachments, Conversations int
}

func rowCounts(ctx context.Context, p *profile) (rowCount, error) {
	var out rowCount
	tx, err := p.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_origins`).Scan(&out.Origins); err != nil {
		return out, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM conversation_attachments`).Scan(&out.Attachments); err != nil {
		return out, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM conversations`).Scan(&out.Conversations); err != nil {
		return out, err
	}
	return out, nil
}
