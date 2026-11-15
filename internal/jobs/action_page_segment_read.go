package jobs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// actionSegmentSize reads one retained predecessor's stable complete prefix.
// An incomplete final line remains visible as incomplete history; its bytes
// stay untouched and are never counted as an action.
func (s *Store) actionSegmentSize(target seam.JobTarget, history string) (int64, bool, error) {
	var size int64
	var torn bool
	err := s.withActions(target, func(dir string) error {
		if history != defaultActionHistory && !validActionSegment(history) {
			return fmt.Errorf("action history segment identity is invalid")
		}
		f, err := os.Open(filepath.Join(dir, history))
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		size = info.Size()
		if size == 0 {
			return nil
		}
		var end [1]byte
		if _, err = f.ReadAt(end[:], size-1); err != nil {
			return err
		}
		if end[0] != '\n' {
			torn = true
			size, err = actionLineStart(f, size)
		}
		return err
	})
	return size, torn, err
}

// actionSegmentPage returns newest first, keeping only limit+1 rows and reading
// progress in a second bounded scan. No history-sized map is retained.
func (s *Store) actionSegmentPage(ctx context.Context, target seam.JobTarget, history string, size, before int64,
	limit int, skip *seam.JobAction) ([]actionPageRow, bool, error) {
	rows := make([]actionPageRow, 0, limit+1)
	var pending *actionPageRow
	cursorSeen := before < 0
	err := scanActionReader(&actionSnapshot{store: s, target: target, history: history, size: size}, target, func(offset int64, record actionJournalRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch record.Phase {
		case "prepared":
			if pending != nil {
				return fmt.Errorf("action journal has overlapping preparations")
			}
			pending = &actionPageRow{offset: offset, action: record.Action}
		case "committed", "aborted":
			if pending == nil || !reflect.DeepEqual(pending.action, record.Action) {
				return fmt.Errorf("action journal has an unmatched settlement")
			}
			if record.Phase == "committed" && pending.offset == before {
				cursorSeen = true
			}
			if record.Phase == "committed" && (before < 0 || pending.offset < before) {
				copied, err := skipCopiedAnchor(record.Action, skip)
				if err != nil {
					return err
				}
				if !copied {
					rows = append(rows, *pending)
					if len(rows) > limit+1 {
						rows = rows[1:]
					}
				}
			}
			pending = nil
		case "progress":
			if pending != nil {
				return fmt.Errorf("action progress precedes preparation settlement")
			}
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if pending != nil {
		return nil, false, fmt.Errorf("action history has unsettled preparation")
	}
	if !cursorSeen {
		return nil, false, jobErr(seam.CodeJobInvalid, "action history cursor is no longer available")
	}
	more := len(rows) > limit
	if more {
		rows = rows[1:]
	}
	selected := make(map[actionPageKey]int, len(rows))
	for i, row := range rows {
		key := actionReceiptKey(row.action.Receipt)
		if prior, ok := selected[key]; ok && !reflect.DeepEqual(rows[prior].action.Receipt, row.action.Receipt) {
			return nil, false, fmt.Errorf("action command has conflicting retained receipts")
		}
		selected[key] = i
	}
	err = scanActionReader(&actionSnapshot{store: s, target: target, history: history, size: size}, target, func(_ int64, record actionJournalRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if record.Phase == "progress" {
			if i, ok := selected[actionReceiptKey(record.Action.Receipt)]; ok {
				if !reflect.DeepEqual(rows[i].action.Receipt, record.Action.Receipt) {
					return fmt.Errorf("action progress changed receipt identity")
				}
				rows[i].action = record.Action
			}
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows, more, nil
}
