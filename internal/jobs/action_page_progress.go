package jobs

import (
	"context"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// actionPageLaterProgress applies the newest proven progress to an admission
// in an older segment. A copied anchor alone is not a second admission.
func (s *Store) actionPageLaterProgress(ctx context.Context, target seam.JobTarget, active string, activeSize int64,
	actions []seam.JobAction, origins map[actionPageKey]string) (resultErr error) {
	if len(actions) == 0 {
		return nil
	}
	selected := make(map[actionPageKey]int, len(actions))
	for i, action := range actions {
		if prior, exists := selected[actionReceiptKey(action.Receipt)]; exists && !reflect.DeepEqual(actions[prior].Receipt, action.Receipt) {
			return fmt.Errorf("action command has conflicting retained receipts")
		}
		selected[actionReceiptKey(action.Receipt)] = i
	}
	updated, reached := make(map[actionPageKey]bool), make(map[actionPageKey]bool)
	defer func() {
		if resultErr == nil {
			return
		}
		for key, i := range selected {
			if !reached[key] && !updated[key] {
				actions[i].ProgressObservation = seam.JobProgressPriorUnknown
			}
		}
	}()
	history := active
	for len(reached) < len(selected) {
		if err := ctx.Err(); err != nil {
			return err
		}
		for id := range selected {
			if origins[id] == history {
				reached[id] = true
			}
		}
		if len(reached) == len(selected) {
			return nil
		}
		size := activeSize
		if history != active {
			var err error
			size, _, err = s.actionSegmentSize(target, history)
			if err != nil {
				return err
			}
		}
		seenHere := make(map[actionPageKey]bool)
		err := scanActionReader(&actionSnapshot{store: s, target: target, history: history, size: size}, target, func(_ int64, row actionJournalRecord) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			id := actionReceiptKey(row.Action.Receipt)
			i, ok := selected[id]
			if !ok || reached[id] || updated[id] || row.Phase != "progress" {
				return nil
			}
			if !reflect.DeepEqual(actions[i].Receipt, row.Action.Receipt) {
				return fmt.Errorf("later action progress conflicts with retained receipt")
			}
			actions[i] = row.Action
			seenHere[id] = true
			return nil
		})
		if err != nil {
			return err
		}
		for id := range seenHere {
			updated[id] = true
		}
		previous, _, err := s.actionPreviousSegment(target, history)
		if err != nil {
			return err
		}
		if previous == "" {
			return fmt.Errorf("retained action segment is not in the current history")
		}
		history = previous
	}
	return nil
}
