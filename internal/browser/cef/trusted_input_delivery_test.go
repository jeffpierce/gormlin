//go:build ceftrustedinput && (windows || linux)

package cef

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func verifyProbeInputFailures(t *testing.T, ctx context.Context, host *Host, handle Handle) {
	t.Helper()
	read, err := host.ReadContextEval(ctx, handle, nil, "''")
	if err != nil {
		t.Fatalf("qualify probe document: %v", err)
	}
	stale := read.Context
	stale.ContextID += "-stale"
	staleCtx := seam.WithBrowserInputContext(ctx, stale)
	staleCtx = diag.WithDispatch(staleCtx, diag.Dispatch{ID: "stale-input-probe", Action: "click_selector"})
	err = host.ClickContext(staleCtx, handle, 100, 100, 0, 1, 0)
	var delivery *inputDeliveryError
	if !errors.As(err, &delivery) || delivery.RefusalCode() != "input_document_changed" {
		t.Fatalf("stale document must refuse before native click: %v", err)
	}
	t.Logf("stale input handle=%d: %v", handle, delivery)

	// The native click goes to a disabled button. Blink suppresses its click
	// event, leaving the document unable to acknowledge the dispatched unit.
	liveCtx := seam.WithBrowserInputContext(ctx, read.Context)
	liveCtx = diag.WithDispatch(liveCtx, diag.Dispatch{ID: "unconfirmed-input-probe", Action: "click_selector"})
	err = host.ClickContext(liveCtx, handle, 370, 40, 0, 1, 0)
	if !errors.As(err, &delivery) || !delivery.InputDeliveryUnconfirmed() ||
		delivery.cause != "trusted_document_ack_timeout" {
		t.Fatalf("disabled button click must finish with unconfirmed delivery: %v", err)
	}
	t.Logf("unconfirmed input handle=%d: %v", handle, delivery)

	// Allow the arming and native dispatch checks. Revoke ownership when the
	// matching DOM event is about to be attributed to the agent's input.
	var checks atomic.Int32
	leasedCtx := WithInputGuard(liveCtx, func() error {
		if checks.Add(1) > 2 {
			return errors.New("probe input owner changed")
		}
		return nil
	})
	leasedCtx = diag.WithDispatch(leasedCtx, diag.Dispatch{ID: "owner-change-input-probe", Action: "click_selector"})
	err = host.ClickContext(leasedCtx, handle, 100, 100, 0, 1, 0)
	if !errors.As(err, &delivery) || !delivery.InputDeliveryUnconfirmed() ||
		delivery.cause != "input_owner_changed_after_dispatch" {
		t.Fatalf("input after owner change must finish unconfirmed: %v", err)
	}
}
