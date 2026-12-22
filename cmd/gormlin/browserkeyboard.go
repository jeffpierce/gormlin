package main

import (
	"context"
	"errors"
	"runtime"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	cefShiftDown   int64 = 1 << 1
	cefControlDown int64 = 1 << 2
	cefAltDown     int64 = 1 << 3
	cefCommandDown int64 = 1 << 7
	cefAltGrDown   int64 = 1 << 12
)

func keyboardAction(key, modifiers int64) (string, string, bool) {
	if modifiers&(cefCommandDown|cefControlDown|cefAltDown|cefAltGrDown) == 0 {
		// F6 / Shift+F6 leave a focused page for the shell's focus zones on
		// every OS. Key zero is macOS native focus traversal out of the page.
		if key == 0x75 || (key == 0 && runtime.GOOS == "darwin") {
			name := "F6"
			if key == 0 {
				name = "NativeFocusTraversal"
			}
			if modifiers&cefShiftDown != 0 {
				return name, "focus_zone_previous", true
			}
			return name, "focus_zone_next", true
		}
		// macOS: Esc leaves the page; elsewhere it stops a load (bareKeyAction).
		if key == 0x1b && runtime.GOOS == "darwin" {
			return "Escape", "focus_chatbar", true
		}
	}
	if name, action, ok := bareKeyAction(key, modifiers); ok {
		return name, action, true
	}
	if name, action, ok := viewSourceKeyAction(key, modifiers); ok { // Command+Option+U on macOS
		return name, action, true
	}
	// Lock-state, repeat and left/right flags are metadata, not extra chords.
	if runtime.GOOS == "darwin" {
		if modifiers&cefCommandDown == 0 ||
			modifiers&(cefControlDown|cefAltDown|cefAltGrDown) != 0 {
			return "", "", false
		}
	} else if modifiers&cefControlDown == 0 ||
		modifiers&(cefAltDown|cefCommandDown|cefAltGrDown) != 0 {
		return "", "", false
	}
	shift := modifiers&cefShiftDown != 0
	zoomKey := func() (string, bool) {
		switch key {
		case 0xbb, 0x6b:
			return "+", true
		case 0xbd, 0x6d:
			return "-", true
		case 0x30, 0x60:
			return "0", true
		default:
			return "", false
		}
	}
	if name, ok := zoomKey(); ok {
		switch name {
		case "+":
			return name, "page_zoom_in", true
		case "-":
			return name, "page_zoom_out", true
		default:
			return name, "page_zoom_reset", true
		}
	}
	switch key {
	case 0x4c:
		if shift {
			return "", "", false
		}
		return "L", "focus_address", true
	case 0x54:
		if shift {
			return "T", "reopen_closed_tab", true
		}
		return "T", "new_tab", true
	case 0x21, 0x22: // PageUp / PageDown: Ctrl switches tab, Ctrl+Shift moves it
		if !shift {
			if key == 0x21 {
				return "PageUp", "prev_tab", true
			}
			return "PageDown", "next_tab", true
		}
		if key == 0x21 {
			return "PageUp", "move_tab_left", true
		}
		return "PageDown", "move_tab_right", true
	case 0x57:
		if shift {
			return "", "", false
		}
		return "W", "close_tab", true
	default:
		return chromeKeyAction(key, shift)
	}
}

func (b *browserWiring) routeKeyboardShortcut(ev cef.Event) {
	key, action, ok := keyboardAction(ev.Keyboard.WindowsKeyCode, ev.Keyboard.Modifiers)
	if !ok {
		b.log.Debug("browser keyboard chord not in shortcut table", "module", "browser",
			"handle", ev.Handle, "windows_key_code", ev.Keyboard.WindowsKeyCode,
			"modifiers", ev.Keyboard.Modifiers, "goos", runtime.GOOS)
		return
	}
	if action == "stop_loading" && !b.activeTabLoading() {
		b.log.Debug("browser keyboard chord not acted on", "module", "browser", "handle", ev.Handle,
			"key", key, "action", action, "cause", "page_not_loading")
		return // Esc on an idle page is the page's key, not a browser event
	}
	receipt := bridge.BrowserKeyboardShortcut{ReceiptID: string(seam.NewOpaqueID()), Key: key, Action: action, Outcome: "rejected"}
	b.mu.Lock()
	receipt.TargetID, receipt.Generation = b.targetID, b.generation
	active := b.activeHandle == ev.Handle && b.tabs[ev.Handle] != nil
	tabID := b.activeTabID
	binding := browserTargetBinding{handle: b.activeHandle, targetID: b.targetID, generation: b.generation}
	b.mu.Unlock()
	if !active {
		receipt.ErrorCode = "inactive_native_target"
		b.publishKeyboard(receipt)
		return
	}
	// The person's shortcut acts even while an agent drives (gormlin:189 #4);
	// the driving operation is marked so its next browser call re-reads.
	b.keyboardActed(receipt.ReceiptID, action, tabID)
	ctx, cancel := context.WithTimeout(context.Background(), keyboardActionTimeout)
	defer cancel()
	var err error
	switch action {
	case "focus_address", "focus_chatbar", "focus_zone_next", "focus_zone_previous":
		if b.focusAddress == nil {
			err = errors.New("native shell focus callback is not configured")
			receipt.ErrorCode = "native_focus_unavailable"
			break
		}
		err = b.focusAddress(ctx)
		if err != nil {
			receipt.ErrorCode = "native_focus_failed"
			b.log.Warn("browser native focus handoff failed", "effect", "keyboard_focus_stayed_in_the_page_view", "module", "browser",
				"receipt_id", receipt.ReceiptID, "action", action, "error", err)
		}
	case "new_tab", "new_secure_tab":
		if _, err = b.createTabWith(ctx, b.newTabURL("", "keyboard_"+action, true), false, tabCreateOptions{secure: action == "new_secure_tab"}); err != nil {
			receipt.ErrorCode = "tab_create_failed"
			b.logNewTabRefused(receipt.ErrorCode, err.Error())
		}
	case "close_tab":
		guarded := withBrowserTarget(ctx, binding)
		var navigation *seam.BrowserNavigationReceipt
		navigation, err = b.closeTab(guarded, tabID)
		if navigation != nil {
			receipt.ErrorCode = navigation.ErrorCode
			switch navigation.Outcome {
			case "issued":
				receipt.Outcome = "forwarded"
			case "effect_interrupted":
				receipt.Outcome = "effect_interrupted"
			default:
				receipt.Outcome = "rejected"
			}
			b.publishKeyboard(receipt)
			return
		}
	case "reopen_closed_tab":
		err = b.reopenClosedTab(ctx)
	case "move_tab_left":
		err = b.moveTabBy(tabID, -1)
	case "move_tab_right":
		err = b.moveTabBy(tabID, 1)
	case "page_zoom_in", "page_zoom_out", "page_zoom_reset":
		err = b.applyPageZoom(ctx, ev.Handle, action, receipt.ReceiptID, keyboardZoomSource(ev))
	default:
		err = b.runChromeShortcut(ctx, action, tabID, binding)
	}
	if err != nil {
		if receipt.ErrorCode == "" {
			receipt.ErrorCode = "shortcut_action_failed"
		}
		receipt.Outcome = "rejected"
	} else {
		receipt.Outcome = "forwarded"
	}
	b.publishKeyboard(receipt)
}

// keyboardActed marks the operation driving the browser, if any, before the
// person's shortcut acts. Shortcuts that leave the page as it was (moving the
// keyboard to the shell, showing a panel, saving a bookmark) mark nothing;
// Esc's stop marks through stopSelectedBrowserLoad.
func (b *browserWiring) keyboardActed(receiptID, action, tabID string) {
	switch action {
	case "focus_address", "focus_chatbar", "focus_zone_next", "focus_zone_previous", "bookmark_page", "stop_loading":
		return
	}
	if b.ownership == nil || uiOnlyShortcut(action) {
		return
	}
	b.fileGateEpoch.Add(1)
	if marked := b.ownership.MarkOperatorActed("keyboard_"+action, tabID); marked != "" {
		b.log.Info("browser keyboard shortcut acted while an agent drove", "module", "browser", "receipt", true,
			"receipt_id", receiptID, "action", action, "tab_id", tabID, "marked_operation_id", marked)
	}
}

func (b *browserWiring) publishKeyboard(receipt bridge.BrowserKeyboardShortcut) {
	b.log.Info("browser keyboard shortcut", "module", "browser", "receipt_id", receipt.ReceiptID,
		"key", receipt.Key, "action", receipt.Action, "target_id", receipt.TargetID,
		"generation", receipt.Generation, "outcome", receipt.Outcome, "error_code", receipt.ErrorCode)
	b.mu.Lock()
	b.lastKeyboard = &receipt
	b.mu.Unlock()
	b.postState()
}
