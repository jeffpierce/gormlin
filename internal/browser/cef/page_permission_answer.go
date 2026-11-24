//go:build windows || darwin || linux

package cef

/*
#include "shim_page_permission_store.h"
*/
import "C"
import (
	"context"
	"fmt"
)

// A returned error never substitutes for callback ownership. A consumed
// callback is recorded before any later setting/claim reconciliation.
func (h *Host) RespondPagePermissionCurrent(id uint64, d PagePermissionDecision, keep ChromiumKeeps,
	profile PagePermissionProfile, admit func() (PagePermissionStamp, error), settle func(bool)) (PagePermissionAnswerObservation, error) {
	o := PagePermissionAnswerObservation{Callback: PagePermissionCallbackHeld}
	var stamp PagePermissionStamp
	t := h.Dispatch(context.Background(), DispatchOrdinary, func() error {
		var err error
		stamp, err = admit()
		return err
	}, func() error {
		o.Callback = PagePermissionCallbackUnknown
		result := int(C.shim_page_permission_respond_current(C.ulonglong(id), C.int(d), C.int(keep), C.ulonglong(stamp.ConfigRevision), C.ulonglong(stamp.SessionRevision)))
		o.nativeResult(result)
		if result == 1 {
			confirmed := int(C.shim_page_permission_effect_reconcile(C.ulonglong(profile.Browser.epoch), C.ulonglong(id),
				C.ulonglong(profile.Browser.token), C.ulonglong(profile.Generation.token), C.ulonglong(stamp.ConfigRevision), C.ulonglong(stamp.SessionRevision)))
			if confirmed != 1 {
				return &DispatchError{Code: "effect_interrupted", EffectStarted: true, Cause: ErrPagePermissionShadowUnavailable}
			}
			o.ShadowConfirmed = true
			if settle != nil {
				settle(true)
			}
			return nil
		}
		if settle != nil && result != -5 {
			settle(false)
		}
		switch result {
		case 0:
			return fmt.Errorf("%w: request %d", ErrPagePermissionGone, id)
		case -3:
			return ErrPagePermissionRuleChanged
		case -4:
			return ErrPagePermissionShadowUnavailable
		case -5:
			return &DispatchError{Code: "effect_interrupted", EffectStarted: true, Cause: ErrPagePermissionShadowUnavailable}
		default:
			return fmt.Errorf("cef: page permission answer refused (%d)", result)
		}
	})
	_, err := t.Wait(context.Background())
	return o, err
}

var ErrPagePermissionShadowUnavailable = fmt.Errorf("cef: the browser has not finished applying the current page permissions")

func (h *Host) RefreshPagePermissionPolicy() error {
	return h.Do(func() error {
		if C.shim_page_permission_reconcile(C.ulonglong(h.life.epoch)) == 0 {
			return ErrPagePermissionShadowUnavailable
		}
		return nil
	})
}
