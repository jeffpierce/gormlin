//go:build windows || darwin || linux

package cef

/*
#include "shim_page_permission_store.h"
*/
import "C"
import "context"

// F publishes phase 3 only after actual native shutdown returned. A queue
// refusal, doneCh, timeout or shutdown entry is not this witness.
func (h *Host) PagePermissionEffectsRetired() bool { return h.life.phase.Load() == 3 }

//export goCefPagePermissionEffectRetired
func goCefPagePermissionEffectRetired(epoch, id C.ulonglong, cause C.int) {
	owner, ok := nativeHosts.Load(uint64(epoch))
	if !ok {
		return
	}
	why := "native_effect_profile_retiring"
	if cause == 5 {
		why = "native_effect_shutdown"
	}
	// This is a lifetime fact, not optional UI telemetry. Publish directly to
	// the existing bounded owner using memory only; no lossy h.events hop.
	if reader := owner.(*Host).pagePermissionPolicy.Load(); reader != nil && reader.effectRetired != nil {
		reader.effectRetired(uint64(id), why)
	}
}

// This NEVER invokes a pending permission callback. It only reconciles the
// exact retained native effect/context against the still-current rule owner.
func (h *Host) ReconcilePagePermissionEffect(id uint64, p PagePermissionProfile,
	admit func() (PagePermissionStamp, error)) (int, error) {
	result := -1
	var stamp PagePermissionStamp
	t := h.Dispatch(context.Background(), DispatchOrdinary, func() error {
		var err error
		stamp, err = admit()
		return err
	}, func() error {
		result = int(C.shim_page_permission_effect_reconcile(C.ulonglong(p.Browser.epoch), C.ulonglong(id), C.ulonglong(p.Browser.token),
			C.ulonglong(p.Generation.token), C.ulonglong(stamp.ConfigRevision), C.ulonglong(stamp.SessionRevision)))
		if result != 1 {
			return ErrPagePermissionShadowUnavailable
		}
		return nil
	})
	_, err := t.Wait(context.Background())
	return result, err
}

// Release only drops an exact effect lease. No callback or setting is changed.
// A definite transport refusal leaves the caller's cleanup owner outstanding.
func (h *Host) ReleasePagePermissionEffect(id uint64, p PagePermissionProfile) error {
	t := h.Dispatch(context.Background(), DispatchLifecycle, nil, func() error {
		C.shim_page_permission_effect_release(C.ulonglong(p.Browser.epoch), C.ulonglong(id), C.ulonglong(p.Browser.token), C.ulonglong(p.Generation.token))
		return nil
	})
	_, err := t.Wait(context.Background())
	return err
}

func (h *Host) CancelPagePermission(id uint64, p PagePermissionProfile) (PagePermissionAnswerObservation, error) {
	o := PagePermissionAnswerObservation{Callback: PagePermissionCallbackHeld}
	t := h.Dispatch(context.Background(), DispatchLifecycle, nil, func() error {
		o.Callback = PagePermissionCallbackUnknown
		result := int(C.shim_page_permission_cancel(C.ulonglong(p.Browser.epoch), C.ulonglong(id), C.ulonglong(p.Browser.token), C.ulonglong(p.Generation.token)))
		o.nativeResult(result)
		if result != 0 && result != 1 {
			o.Callback = PagePermissionCallbackUnknown
			return ErrPagePermissionRuleChanged
		}
		return nil
	})
	_, err := t.Wait(context.Background())
	return o, err
}
