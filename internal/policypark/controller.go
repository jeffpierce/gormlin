package policypark

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Store is the in-process conversation owner of policy-park rulings. The
// controller delegates every state transition to it.
type Store interface {
	BeginPolicyParkRuling(context.Context, seam.PolicyParkRulingCommand) (seam.PolicyParkRulingReceipt, error)
	ReadPolicyRulingWork(context.Context, seam.OpaqueID) (conversation.PolicyRulingWork, error)
	CompletePolicyParkRaise(context.Context, seam.OpaqueID, seam.ConfigApplyReceipt, error) (seam.PolicyParkRulingReceipt, error)
}

// Controller drives a Raise ruling's settings edit through the ordinary config
// authority. It does not own resume, cancellation, or provider dispatch.
type Controller struct {
	store  Store
	config seam.ConfigControl
	log    *slog.Logger
}

var _ seam.PolicyParkRulingAuthority = (*Controller)(nil)

func NewController(store Store, control seam.ConfigControl, log *slog.Logger) (*Controller, error) {
	if nilDependency(store) || nilDependency(control) || log == nil {
		return nil, errors.New("policy park ruling controller requires store, config control, and logger")
	}
	return &Controller{store: store, config: control, log: log}, nil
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
// pending Raise is driven here; Send once and Cancel return their state.
func (c *Controller) RulePolicyPark(ctx context.Context, command seam.PolicyParkRulingCommand) (seam.PolicyParkRulingReceipt, error) {
	receipt, err := c.store.BeginPolicyParkRuling(ctx, command)
	if err != nil || receipt.Action != seam.PolicyParkRaise || receipt.State != "pending" {
		return receipt, err
	}
	return c.applyRaise(ctx, receipt.CommandID)
}

// applyRaise applies a pending Raise's settings edit once and hands the config
// authority's result to the ruling, which records it and carries any failure
// back here. A Cancel or Stop that won before the edit leaves nothing to apply.
func (c *Controller) applyRaise(ctx context.Context, commandID seam.OpaqueID) (seam.PolicyParkRulingReceipt, error) {
	work, err := c.store.ReadPolicyRulingWork(ctx, commandID)
	if err != nil {
		return seam.PolicyParkRulingReceipt{}, fmt.Errorf("read policy ruling work %s: %w", commandID, err)
	}
	if work.Receipt.State != "pending" {
		c.log.Info("policypark.raise_not_applied", "module", "policypark", "operation_id", work.Receipt.OperationID,
			"command_id", commandID, "ruling_state", work.Receipt.State, "cause", work.Receipt.Cause)
		return work.Receipt, nil
	}
	applied, applyErr := c.config.ApplyConfig(ctx, *work.ConfigCommand)
	c.log.Debug("policypark.raise_config_result", "module", "policypark", "operation_id", work.Receipt.OperationID,
		"command_id", commandID, "config_command_id", work.Receipt.ConfigCommandID, "config_receipt_id", applied.ReceiptID,
		"config_outcome", applied.Outcome, "apply_failed", applyErr != nil)
	return c.store.CompletePolicyParkRaise(ctx, commandID, applied, applyErr)
}
