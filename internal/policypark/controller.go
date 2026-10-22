package policypark

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Store is the durable conversation owner for policy-park rulings. The
// controller intentionally delegates every state transition to this owner.
type Store interface {
	BeginPolicyParkRuling(context.Context, seam.PolicyParkRulingCommand) (seam.PolicyParkRulingReceipt, error)
	ReadPolicyRulingWork(context.Context, seam.OpaqueID, seam.OpaqueID) (conversation.PolicyRulingWork, error)
	ReadPolicyParkRuling(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.PolicyParkRulingReceipt, error)
	CompletePolicyParkRaise(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.PolicyParkRulingReceipt, error)
	ReadPendingPolicyRulings(context.Context, seam.OpaqueID, seam.OpaqueID, int) ([]conversation.PolicyRulingWork, bool, error)
}

// Controller drives durable Raise intents through the ordinary config
// authority. It does not own resume, cancellation, or provider dispatch.
type Controller struct {
	store     Store
	config    seam.ConfigControl
	principal seam.OpaqueID
	log       *slog.Logger
}

var _ seam.PolicyParkRulingAuthority = (*Controller)(nil)

func NewController(store Store, control seam.ConfigControl, principal seam.OpaqueID, log *slog.Logger) (*Controller, error) {
	if nilDependency(store) || nilDependency(control) || principal == "" || log == nil {
		return nil, errors.New("policy park ruling controller requires store, config control, principal, and logger")
	}
	return &Controller{store: store, config: control, principal: principal, log: log}, nil
}

func nilDependency(value any) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}

// RulePolicyPark records the ruling before any config effect. Only a newly
// pending Raise is driven here; Send once and Cancel return their durable state.
func (c *Controller) RulePolicyPark(ctx context.Context, command seam.PolicyParkRulingCommand) (seam.PolicyParkRulingReceipt, error) {
	receipt, err := c.store.BeginPolicyParkRuling(ctx, command)
	if err != nil {
		return receipt, err
	}
	if receipt.Action != seam.PolicyParkRaise || receipt.State != "pending" {
		return receipt, nil
	}
	return c.ProcessRaise(ctx, receipt.CommandID)
}

// ProcessRaise replays the exact command retained by conversation storage. A
// failed ApplyConfig call is ambiguous: Complete is still required to discover
// an authoritative record that may already have committed.
func (c *Controller) ProcessRaise(ctx context.Context, commandID seam.OpaqueID) (seam.PolicyParkRulingReceipt, error) {
	work, err := c.store.ReadPolicyRulingWork(ctx, c.principal, commandID)
	if err != nil {
		return seam.PolicyParkRulingReceipt{}, fmt.Errorf("read policy ruling work %s: %w", commandID, err)
	}
	if work.Receipt.CommandID != commandID || work.Receipt.Action != seam.PolicyParkRaise || work.ConfigCommand == nil {
		return work.Receipt, fmt.Errorf("policy ruling %s is not a pending Raise with retained config work", commandID)
	}
	if work.Receipt.State != "pending" {
		if work.Receipt.State == "superseded" && work.Receipt.ConfigReceipt == nil {
			// Cancel may win after the config commit but before its receipt is
			// linked. Observe that actual effect; never apply a superseded edit.
			observed, observeErr := c.store.CompletePolicyParkRaise(ctx, c.principal, commandID)
			if errors.Is(observeErr, sql.ErrNoRows) {
				return work.Receipt, nil // No edit was issued before Cancel won.
			}
			return observed, observeErr
		}
		return work.Receipt, nil
	}
	configCommand := *work.ConfigCommand
	if configCommand.CommandID == "" || configCommand.Source != "policy_park_ruling" || configCommand.Endpoint == nil {
		return work.Receipt, fmt.Errorf("policy ruling %s has incomplete retained config provenance", commandID)
	}
	_, applyErr := c.config.ApplyConfig(ctx, configCommand)
	completed, completeErr := c.store.CompletePolicyParkRaise(ctx, c.principal, commandID)
	if completeErr == nil {
		return completed, nil
	}

	// A commit can succeed while a completion acknowledgement is lost. Prefer
	// the actual durable ruling when storage now shows that it completed.
	actual, readErr := c.store.ReadPolicyParkRuling(ctx, c.principal, commandID)
	if readErr == nil && actual.CommandID == commandID && actual.State != "pending" && actual.ConfigReceipt != nil {
		return actual, nil
	}
	joined := errors.Join(applyErr, completeErr, readErr)
	if joined == nil {
		joined = completeErr
	}
	c.logRaiseFailure(work, joined)
	if readErr == nil {
		return actual, fmt.Errorf("policy ruling %s remains %s: %w", commandID, actual.State, joined)
	}
	return completed, fmt.Errorf("policy ruling %s completion is unresolved: %w", commandID, joined)
}

func (c *Controller) logRaiseFailure(work conversation.PolicyRulingWork, err error) {
	c.log.Error("policypark.raise_unresolved", "module", "policypark", "operation_id", work.Receipt.OperationID,
		"command_id", work.Receipt.CommandID, "config_command_id", work.Receipt.ConfigCommandID,
		"ruling_state", work.Receipt.State, "cause_type", fmt.Sprintf("%T", err))
}
