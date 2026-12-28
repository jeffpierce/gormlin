//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
extern unsigned int shim_context_readiness_state(void);
extern int shim_content_profile_is_dark(void);
*/
import "C"

import (
	"context"
	"fmt"
	"time"
)

const (
	// Bits 0-2 content, shell, secure ready; bits 3-5 the same reported nil
	// (context_readiness.c).
	requestContextReadyMask  = 0x07
	requestContextFailedMask = 0x38
	requestContextWaitLimit  = 5 * time.Second
	requestContextPollPeriod = 33 * time.Millisecond
)

func (h *Host) waitRequestContexts(parent context.Context) error {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, requestContextWaitLimit)
	defer cancel()
	ticker := time.NewTicker(requestContextPollPeriod)
	defer ticker.Stop()
	started := time.Now()
	var state uint32
	for {
		var profileDark bool
		err := h.DoContext(ctx, func() error {
			state = uint32(C.shim_context_readiness_state())
			if state&requestContextReadyMask == requestContextReadyMask {
				profileDark = C.shim_content_profile_is_dark() != 0
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("cef: waiting for request-context initialization: ready_mask=0x%02x: %w", state, err)
		}
		if state&requestContextFailedMask != 0 {
			return fmt.Errorf("cef: request-context initialization callback reported a nil context: ready_mask=0x%02x", state)
		}
		if state&requestContextReadyMask == requestContextReadyMask {
			reauth, reauthCause := profileReauth()
			bubble, bubbleCause := profileDownloadBubble()
			check, checkCause := profileDownloadCheck()
			secure, secureOff := securePrefFields()
			h.log.Info("cef.request_contexts.ready", append([]any{"module", moduleBrowser,
				"receipt", true, "content_ready", true, "shell_ready", true, "secure_ready", true,
				"profile_dark", profileDark,
				"password_reauth", reauth, "password_reauth_cause", reauthCause,
				"chrome_download_bubble", bubble, "chrome_download_bubble_cause", bubbleCause,
				"google_download_check", check, "google_download_check_cause", checkCause,
				"stale_site_relay", staleRelay(),
				"wait_ms", time.Since(started).Milliseconds()}, secure...)...)
			if staleRelay() == "not_cleared" {
				h.log.Error("cef.site_relay.stale_setting_stays", "module", moduleBrowser, "receipt", true,
					"cause", "chromium_refused_the_default_proxy_setting", "effect", "ordinary_pages_cannot_load")
			}
			if !profileDark {
				h.log.Warn("cef.content_profile.dark_unconfirmed", "module", moduleBrowser,
					"receipt", true, "context", ContentContext, "cause", "CEF did not report a dark Chrome profile after initialization")
			}
			if !secureOff {
				h.log.Warn("cef.secure_prefs.not_all_off", append([]any{"module", moduleBrowser,
					"receipt", true, "cause", "secure_pref_not_off", "effect", "secure_tab_prefs_not_fully_locked_down"}, secure...)...)
			}
			if bubble != "auto_open_off" {
				h.log.Warn("cef.download_bubble.not_suppressed", "effect", "chromium_download_bubble_may_show", "module", moduleBrowser,
					"state", bubble, "cause", bubbleCause)
			}
			if check != "off" {
				h.log.Warn("cef.download_check.not_off", "effect", "google_is_told_of_downloads", "module", moduleBrowser,
					"state", check, "cause", checkCause)
			}
			if err := h.settleChromiumAtStart(); err != nil {
				return fmt.Errorf("cef: initial page-permission reset: %w", err)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			h.log.Error("cef.request_contexts.wait_failed", "effect", "browser_cannot_start", "module", moduleBrowser,
				"receipt", true, "ready_mask", state,
				"wait_ms", time.Since(started).Milliseconds(), "cause", ctx.Err())
			return fmt.Errorf("cef: request-context initialization timed out or was canceled: ready_mask=0x%02x: %w", state, ctx.Err())
		case <-h.doneCh:
			return fmt.Errorf("cef: request-context initialization interrupted: ready_mask=0x%02x: %w", state, ErrHostClosed)
		case <-ticker.C:
		}
	}
}
