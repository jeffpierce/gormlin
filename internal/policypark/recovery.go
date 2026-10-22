package policypark

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const recoveryPageSize = 100

// RecoverPendingRaises makes one bounded-page sweep over durable pending
// Raise intents. Each command is attempted at most once during this call.
func (c *Controller) RecoverPendingRaises(ctx context.Context) error {
	var after seam.OpaqueID
	seen := make(map[string]struct{})
	var failures []error
	for {
		items, hasMore, err := c.store.ReadPendingPolicyRulings(ctx, c.principal, after, recoveryPageSize)
		if err != nil {
			return errors.Join(append(failures, fmt.Errorf("read pending policy ruling page after %s: %w", after, err))...)
		}
		if len(items) == 0 {
			if hasMore {
				failures = append(failures, fmt.Errorf("pending policy ruling page after %s was empty with more rows", after))
			}
			return errors.Join(failures...)
		}
		lastID := items[len(items)-1].Receipt.CommandID
		if lastID == "" || string(lastID) <= string(after) {
			failures = append(failures, fmt.Errorf("pending policy ruling cursor did not advance after %s", after))
			return errors.Join(failures...)
		}
		for _, work := range items {
			id := work.Receipt.CommandID
			if id == "" {
				failures = append(failures, fmt.Errorf("pending policy ruling page after %s contained an empty command ID", after))
				continue
			}
			if _, exists := seen[string(id)]; exists {
				continue
			}
			seen[string(id)] = struct{}{}
			if work.Receipt.Action != seam.PolicyParkRaise || (work.Receipt.State != "pending" && work.Receipt.State != "superseded") {
				err := fmt.Errorf("recovery returned non-pending Raise state %s", work.Receipt.State)
				c.log.Error("policypark.recovery_item_invalid", "module", "policypark", "operation_id", work.Receipt.OperationID,
					"command_id", id, "ruling_state", work.Receipt.State, "cause_type", fmt.Sprintf("%T", err))
				failures = append(failures, fmt.Errorf("policy ruling operation %s command %s: %w", work.Receipt.OperationID, id, err))
				continue
			}
			if _, err = c.ProcessRaise(ctx, id); err != nil {
				failures = append(failures, fmt.Errorf("policy ruling operation %s command %s: %w", work.Receipt.OperationID, id, err))
			}
		}
		after = lastID
		if !hasMore {
			return errors.Join(failures...)
		}
	}
}
