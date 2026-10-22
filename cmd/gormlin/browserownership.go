package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/browser/cef"
	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/browser/ownership"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func (b *browserWiring) configureOwnership(db *ledger.Ledger, endpoint seam.SurfaceEndpoint, cancel func(context.Context, seam.OpaqueID) (seam.CancelOutcome, error)) {
	b.ownerStore = ownership.NewStore(db)
	b.libraryStore = browserlibrary.NewStore(db)
	b.ownerEndpoint = endpoint
	b.cancelOperation = cancel
}

func (b *browserWiring) startOwnership(ctx context.Context) error {
	if b.ownerStore == nil {
		return fmt.Errorf("browser: ownership store unavailable")
	}
	a, err := ownership.New(ctx, b.ownerStore, b.targetID, b.generation, b.ownerEndpoint,
		b.setNativeTabOwners, b.postState, b.log)
	if err != nil {
		return err
	}
	b.ownership = a
	return nil
}

// registerOwnershipPrincipal admits another trusted ingress' host-opened
// endpoint as an equal browser ownership principal (browser-ownership.v1's
// bound Discord path). It is host Go code only: no bridge action reaches it, so
// page content can never author an ownership surface. The ingress calls this
// once it has opened its own seam.SurfaceEndpoint, and withdraws on loss.
func (b *browserWiring) registerOwnershipPrincipal(kind string, endpoint seam.SurfaceEndpoint) error {
	if b.ownership == nil {
		return fmt.Errorf("browser ownership unavailable")
	}
	p, err := b.ownership.RegisterPrincipal(kind, endpoint)
	if err != nil {
		return err
	}
	b.log.Info("browser ownership principal admitted", "module", "browser", "receipt", true,
		"principal_kind", p.Kind, "endpoint_id", p.Endpoint.EndpointID, "endpoint_generation", p.Endpoint.Generation)
	b.postState()
	return nil
}

// withdrawOwnershipPrincipal drops an ingress' surface. A lease it still owns is
// released back to the human by the ownership watcher with its own receipt.
func (b *browserWiring) withdrawOwnershipPrincipal(endpoint seam.SurfaceEndpoint) error {
	if b.ownership == nil {
		return fmt.Errorf("browser ownership unavailable")
	}
	if _, err := b.ownership.WithdrawPrincipal(endpoint); err != nil {
		return err
	}
	b.postState()
	return nil
}

func (b *browserWiring) ownerSnapshot() seam.BrowserOwnership {
	if b.ownership == nil {
		return seam.BrowserOwnership{State: "unavailable", Cause: "ownership_not_initialized"}
	}
	return b.ownership.Snapshot()
}

func (b *browserWiring) admitBrowserMutation(ctx context.Context, action string) (context.Context, error) {
	if b.ownership == nil {
		return nil, fmt.Errorf("browser ownership unavailable")
	}
	e := tools.ExecutionContextFrom(ctx)
	o := e.AcceptedOrigin
	if o == nil {
		return nil, fmt.Errorf("browser ownership: accepted origin unavailable")
	}
	actor := seam.BrowserActor{OperationID: e.OperationID, ConversationID: o.ConversationID, StandingAgentID: e.StandingAgentID, PrincipalID: o.Endpoint.PrincipalID, HostID: o.Endpoint.HostID,
		EndpointID: o.Endpoint.EndpointID, EndpointGeneration: o.Endpoint.Generation, AttachmentID: o.AttachmentID, AttachmentRevision: o.AttachmentRevision, AcceptedAt: e.AcceptedAt}
	b.mu.Lock()
	binding := browserTargetBinding{handle: b.activeHandle, targetID: b.targetID, generation: b.generation}
	b.mu.Unlock()
	if binding.handle == 0 {
		return nil, fmt.Errorf("browser target unavailable")
	}
	guard, err := b.ownership.Acquire(ctx, actor, e.OperationDone)
	b.log.Info("browser ownership admission", "module", "browser", "receipt", true, "operation_id", e.OperationID, "tool_call_id", e.ToolCallID, "action", action, "admitted", err == nil)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	unchanged := b.activeHandle == binding.handle && b.targetID == binding.targetID && b.generation == binding.generation
	b.mu.Unlock()
	if !unchanged {
		return nil, fmt.Errorf("browser target changed during admission")
	}
	guarded := withBrowserTarget(cef.WithInputGuard(ctx, guard), binding)
	if err := b.ensureRendererViewport(guarded, binding.handle); err != nil {
		return nil, err
	}
	return guarded, nil
}

func ownershipAction(action string) bool {
	return action == "take_wheel" || action == "stop_agent" || action == "resume_agent" || action == "allow_agent"
}

func (b *browserWiring) controlOwnership(ctx context.Context, cmd bridge.BrowserControlEvent, result bridge.BrowserControlResult) bridge.BrowserControlResult {
	intervention := cmd.Action == "take_wheel" || cmd.Action == "stop_agent"
	if b.ownership == nil || (!intervention && cmd.ExpectedOwnerRevision == nil) {
		result.Outcome = "rejected"
		result.ErrorCode = "ownership_unavailable"
		return result
	}
	var cancelErr error
	var onResolved func(seam.OpaqueID)
	var resolvedOperation seam.OpaqueID
	if intervention {
		onResolved = func(operation seam.OpaqueID) {
			resolvedOperation = operation
			if cmd.Action != "stop_agent" || operation == "" {
				return
			}
			if b.cancelOperation == nil {
				cancelErr = errors.New("browser operation cancellation unavailable")
				return
			}
			_, cancelErr = b.cancelOperation(ctx, operation)
		}
	}
	var displayedRevision uint64
	if cmd.ExpectedOwnerRevision != nil {
		displayedRevision = *cmd.ExpectedOwnerRevision
	}
	err := b.ownership.Control(cmd.Action, displayedRevision, cmd.ExpectedOwnerOperationID, cmd.Endpoint, onResolved)
	err = errors.Join(err, cancelErr)
	result.InputOwner = b.ownerSnapshot()
	if err != nil {
		result.Outcome = "rejected"
		result.ErrorCode = "ownership_rejected"
		result.Error = err.Error()
	} else {
		result.Outcome = "accepted"
	}
	b.log.Info("browser ownership control", "module", "browser", "receipt", true, "action", cmd.Action,
		"expected_owner_revision", cmd.ExpectedOwnerRevision, "expected_operation_id", cmd.ExpectedOwnerOperationID,
		"requested_target_id", cmd.TargetID, "requested_generation", cmd.Generation,
		"target_id", result.TargetID, "generation", result.Generation,
		"resolved_operation_id", resolvedOperation, "outcome", result.Outcome, "revision", result.InputOwner.Revision)
	b.postState()
	return result
}
