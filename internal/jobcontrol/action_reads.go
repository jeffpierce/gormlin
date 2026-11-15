package jobcontrol

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type exactActionReader interface {
	FindAction(context.Context, seam.JobTarget, seam.OpaqueID) (seam.JobAction, bool, error)
}

func findControlAction(ctx context.Context, store seam.JobRepository, target seam.JobTarget, id seam.OpaqueID) (seam.JobAction, bool, error) {
	if reader, ok := store.(exactActionReader); ok {
		return reader.FindAction(ctx, target, id)
	}
	var found seam.JobAction
	ok := false
	err := visitControlActions(ctx, store, target, func(action seam.JobAction) {
		if action.Receipt.CommandID == id {
			found, ok = action, true
		}
	})
	return found, ok, err
}

func visitControlActions(ctx context.Context, store seam.JobRepository, target seam.JobTarget, visit func(seam.JobAction)) error {
	if reader, ok := store.(seam.JobActionPageRepository); ok {
		var cursor string
		for {
			page, err := reader.ActionPage(ctx, target, cursor, 100)
			if err != nil {
				return err
			}
			for _, action := range page.Actions {
				visit(action)
			}
			if page.NextCursor == "" {
				return nil
			}
			if page.NextCursor == cursor {
				return fmt.Errorf("job action history cursor repeated")
			}
			cursor = page.NextCursor
		}
	}
	// Compatibility for alternative repositories that predate paged reads.
	actions, err := store.Actions(ctx, target)
	if err != nil {
		return err
	}
	for _, action := range actions {
		visit(action)
	}
	return nil
}
