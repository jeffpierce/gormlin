//go:build windows || darwin || linux

package cef

/*
#include "shim_internal.h"
static int popup_close_target(uint64_t epoch,uint64_t token,int browser_id) {
 if(shim_lifecycle_epoch!=epoch || shim_lifecycle_phase!=SHIM_LIFE_RUNNING)return -1;
 shim_lifecycle_browser_t* e=shim_lifecycle_find(token);
 if(!e || e->epoch!=epoch || !e->created || e->retired || !e->browser ||
    e->browser_id!=browser_id || e->popup.key!=token ||
    e->popup.browser!=e->browser || e->popup.browser_id!=browser_id)return 0;
 if(!shim_profile_admits_creation(e->profile))return -1;
 return 1;
}
static int popup_close_owned(uint64_t token,int browser_id) {
 int rc=shim_lifecycle_close(token,0,0);
 // close_browser can synchronously deliver Stay/BeforeClose. Re-find the exact
 // retained projection before setting its latch; never resurrect a cleared one.
 shim_lifecycle_browser_t* e=shim_lifecycle_find(token);
 if(rc>0 && e && !e->retired && !e->declined && e->popup.key==token &&
    e->popup.browser && e->popup.browser_id==browser_id)e->popup.closing=1;
 return rc;
}
*/
import "C"
import (
	"context"
	"fmt"
)

// ClosePagePopupContext retains the dispatch of an ordinary blank-popup close.
// key must be the original native request's epoch/token, not a fresh lookup by
// browser ID. Its Handle is deliberately ignored: popup callbacks may route on
// the opener's handle. Compatibility ClosePagePopup callers are unchanged.
//
// A successful ticket means the close was requested or an existing close joined,
// never that the browser/window retired. The native lifecycle retains that
// owner and honors Stay. A timed-out waiter must observe this same ticket.
func (h *Host) ClosePagePopupContext(ctx context.Context, key BrowserKey, browserID int, guards ...func() error) *DispatchTicket {
	if ctx == nil {
		ctx = context.Background()
	}
	guard := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if h.life.phase.Load() != 0 {
			return ErrHostShuttingDown
		}
		if !key.Valid() || key.epoch != h.life.epoch || browserID < 0 {
			return ErrCloseTargetGone
		}
		if err := checkInputGuard(ctx); err != nil {
			return err
		}
		for _, guard := range guards {
			if guard != nil {
				if err := guard(); err != nil {
					return err
				}
			}
		}
		switch C.popup_close_target(C.uint64_t(key.epoch), C.uint64_t(key.token), C.int(browserID)) {
		case -1:
			return ErrHostShuttingDown
		case 0:
			return ErrCloseTargetGone
		}
		return nil
	}
	return h.Dispatch(ctx, DispatchContent, guard, func() error {
		// Recheck after dispatch diagnostics: logging may yield while the original
		// epoch is cancelled. No fresh admission is acquired for this continuation.
		if err := guard(); err != nil {
			return err
		}
		rc := int(C.popup_close_owned(C.uint64_t(key.token), C.int(browserID)))
		if rc == 0 {
			return ErrCloseTargetGone
		}
		if rc < 0 {
			return fmt.Errorf("cef: native popup close retained blocker %d", rc)
		}
		return nil
	})
}
