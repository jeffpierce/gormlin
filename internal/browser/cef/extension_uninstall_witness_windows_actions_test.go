//go:build ceftrustedinput && cefuninstallwitness && windows

package cef

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/computeruse"
)

var extUninstallWitnessPostMessage = syscall.NewLazyDLL("user32.dll").NewProc("PostMessageW")
var extUninstallWitnessGetAncestor = syscall.NewLazyDLL("user32.dll").NewProc("GetAncestor")
var extUninstallWitnessGetClassName = syscall.NewLazyDLL("user32.dll").NewProc("GetClassNameW")

const (
	extUninstallWitnessWMClose   = 0x0010
	extUninstallWitnessWMKeyDown = 0x0100
	extUninstallWitnessWMKeyUp   = 0x0101
	extUninstallWitnessVKEscape  = 0x1b
)

func invokeNativeUninstallDialog(t *testing.T, owner uintptr, action string) error {
	t.Helper()
	wanted := []string{"Remove", "Entfernen", "Erweiterung entfernen"}
	if action == "cancel" {
		wanted = []string{"Cancel", "Abbrechen"}
	}
	deadline := time.Now().Add(20 * time.Second)
	ownerDialogSeen := false
	for time.Now().Before(deadline) {
		windows := computeruse.ExecuteNative(computeruse.Request{Action: "windows"})
		if !windows.OK {
			return fmt.Errorf("no_dialog: enumerate test-process windows: %s", windows.Cause)
		}
		for _, window := range windows.Windows {
			hwnd, ok := extUninstallWitnessHWND(window.ID)
			if !ok || window.ProcessID != uint32(os.Getpid()) || hwnd == owner ||
				!extUninstallWitnessDialogClass(hwnd) || !extUninstallWitnessOwned(hwnd, owner) {
				continue
			}
			ownerDialogSeen = true
			outline := computeruse.ExecuteNative(computeruse.Request{Action: "inspect", WindowID: window.ID, MaxNodes: 5000})
			if !outline.OK {
				continue
			}
			var button *computeruse.Element
			for i := range outline.Elements {
				element := &outline.Elements[i]
				if element.Role == "button" && element.Enabled && extUninstallWitnessButtonName(element.Name, wanted) &&
					extUninstallWitnessHasPattern(element.Patterns, "invoke") {
					button = element
				}
			}
			if button == nil {
				return fmt.Errorf("no_button: Chrome uninstall dialog has no enabled button among %q", wanted)
			}
			fmt.Printf("UIA_DIALOG_FOUND action=%s title=%q class=%q pid=%d owner_hwnd=%d button=%q\n", action, window.Title, extUninstallWitnessClass(hwnd), window.ProcessID, owner, button.Name)
			invoke := computeruse.ExecuteNative(computeruse.Request{Action: "invoke", WindowID: window.ID, ElementID: button.ID})
			if !invoke.OK {
				return fmt.Errorf("invoke_failed: click Chrome %s button: %s", wanted, invoke.Cause)
			}
			fmt.Printf("UIA_INVOKED action=%s method=invoke button=%q hwnd=%d pid=%d\n", action, wanted, hwnd, window.ProcessID)
			closed, err := extUninstallWitnessWaitClosed(hwnd, owner, window.ProcessID, window.Title)
			if err != nil {
				return err
			}
			if closed {
				fmt.Printf("UIA_CLOSE_WAIT action=%s method=invoke result=closed\n", action)
				return nil
			}
			focus := computeruse.ExecuteNative(computeruse.Request{Action: "focus", WindowID: window.ID, ElementID: button.ID})
			if focus.OK {
				invoke = computeruse.ExecuteNative(computeruse.Request{Action: "invoke", WindowID: window.ID, ElementID: button.ID})
				if !invoke.OK {
					return fmt.Errorf("focus_invoke_failed: invoke Cancel after UIA focus: %s", invoke.Cause)
				}
				fmt.Printf("UIA_INVOKED action=%s method=focus_then_invoke button=%q hwnd=%d pid=%d\n", action, wanted, hwnd, window.ProcessID)
				closed, err = extUninstallWitnessWaitClosed(hwnd, owner, window.ProcessID, window.Title)
				if err != nil {
					return err
				}
				if closed {
					fmt.Printf("UIA_CLOSE_WAIT action=%s method=focus_then_invoke result=closed\n", action)
					return nil
				}
			} else {
				fmt.Printf("UIA_FOCUS action=%s result=failed cause=%q\n", action, focus.Cause)
			}
			if action != "cancel" {
				return fmt.Errorf("invoke_failed: Chrome uninstall dialog remained open after invoking %q and UIA focus/invoke", wanted)
			}
			if err := extUninstallWitnessPostEscape(hwnd, owner, window.ProcessID, window.Title); err != nil {
				return err
			}
			closed, err = extUninstallWitnessWaitClosed(hwnd, owner, window.ProcessID, window.Title)
			if err != nil {
				return err
			}
			if closed {
				fmt.Println("UIA_CLOSE_WAIT action=cancel method=post_escape result=closed")
				return nil
			}
			if err := extUninstallWitnessPostClose(hwnd, owner, window.ProcessID, window.Title); err != nil {
				return err
			}
			closed, err = extUninstallWitnessWaitClosed(hwnd, owner, window.ProcessID, window.Title)
			if err != nil {
				return err
			}
			if closed {
				fmt.Println("UIA_CLOSE_WAIT action=cancel method=post_close result=closed")
				return nil
			}
			return fmt.Errorf("cancel_failed: Chrome uninstall dialog remained open after UIA focus/invoke, Escape, and WM_CLOSE")
		}
		time.Sleep(150 * time.Millisecond)
	}
	if ownerDialogSeen {
		return fmt.Errorf("no_button: Chrome uninstall dialog was found but its confirmation buttons were not exposed by UI Automation")
	}
	return fmt.Errorf("no_dialog: no UI Automation dialog owned by the test window appeared within 20s")
}

func waitNativeUninstallDialog(t *testing.T, owner uintptr, timeout time.Duration) (uintptr, string, error) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		windows := computeruse.ExecuteNative(computeruse.Request{Action: "windows"})
		if !windows.OK {
			return 0, "", fmt.Errorf("enumerate native windows: %s", windows.Cause)
		}
		for _, window := range windows.Windows {
			hwnd, ok := extUninstallWitnessHWND(window.ID)
			if ok && window.ProcessID == uint32(os.Getpid()) && hwnd != owner &&
				extUninstallWitnessDialogClass(hwnd) && extUninstallWitnessOwned(hwnd, owner) {
				return hwnd, window.Title, nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return 0, "", fmt.Errorf("Chrome uninstall dialog was not found before timeout witness deadline")
}

func extUninstallWitnessWaitClosed(hwnd, owner uintptr, pid uint32, title string) (bool, error) {
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		open, err := extUninstallWitnessIsOpen(hwnd, owner, pid, title)
		if err != nil || !open {
			return !open, err
		}
		time.Sleep(150 * time.Millisecond)
	}
	fmt.Printf("UIA_CLOSE_WAIT hwnd=%d result=still_open timeout=20s\n", hwnd)
	return false, nil
}

func extUninstallWitnessIsOpen(hwnd, owner uintptr, pid uint32, title string) (bool, error) {
	windows := computeruse.ExecuteNative(computeruse.Request{Action: "windows"})
	if !windows.OK {
		return false, fmt.Errorf("invoke_failed: observe Chrome dialog close: %s", windows.Cause)
	}
	for _, window := range windows.Windows {
		candidate, ok := extUninstallWitnessHWND(window.ID)
		if ok && candidate == hwnd && window.ProcessID == pid && extUninstallWitnessDialogClass(candidate) &&
			extUninstallWitnessOwned(candidate, owner) {
			return true, nil
		}
	}
	return false, nil
}

func extUninstallWitnessPostEscape(hwnd, owner uintptr, pid uint32, title string) error {
	open, err := extUninstallWitnessIsOpen(hwnd, owner, pid, title)
	if err != nil || !open {
		return err
	}
	if err := extUninstallWitnessPost(hwnd, extUninstallWitnessWMKeyDown, extUninstallWitnessVKEscape, 0x00010001); err != nil {
		return fmt.Errorf("post_escape_failed: WM_KEYDOWN VK_ESCAPE: %w", err)
	}
	if err := extUninstallWitnessPost(hwnd, extUninstallWitnessWMKeyUp, extUninstallWitnessVKEscape, 0xc0010001); err != nil {
		return fmt.Errorf("post_escape_failed: WM_KEYUP VK_ESCAPE: %w", err)
	}
	fmt.Printf("WINDOW_MESSAGE_SENT action=cancel method=post_escape hwnd=%d pid=%d owner_hwnd=%d\n", hwnd, pid, owner)
	return nil
}

func extUninstallWitnessPostClose(hwnd, owner uintptr, pid uint32, title string) error {
	open, err := extUninstallWitnessIsOpen(hwnd, owner, pid, title)
	if err != nil || !open {
		return err
	}
	if err := extUninstallWitnessPost(hwnd, extUninstallWitnessWMClose, 0, 0); err != nil {
		return fmt.Errorf("post_close_failed: WM_CLOSE: %w", err)
	}
	fmt.Printf("WINDOW_MESSAGE_SENT action=cancel method=post_close hwnd=%d pid=%d owner_hwnd=%d\n", hwnd, pid, owner)
	return nil
}

func extUninstallWitnessPost(hwnd uintptr, message, wparam, lparam uintptr) error {
	result, _, callErr := extUninstallWitnessPostMessage.Call(hwnd, message, wparam, lparam)
	if result == 0 {
		return fmt.Errorf("PostMessageW failed: %v", callErr)
	}
	return nil
}

func extUninstallWitnessHWND(id string) (uintptr, bool) {
	raw, _, _ := strings.Cut(id, ":")
	hwnd, err := strconv.ParseUint(raw, 10, 64)
	return uintptr(hwnd), err == nil
}

func extUninstallWitnessOwned(hwnd, owner uintptr) bool {
	root, _, _ := extUninstallWitnessGetAncestor.Call(hwnd, 3) // GA_ROOTOWNER
	return root == owner
}

func extUninstallWitnessClass(hwnd uintptr) string {
	name := make([]uint16, 128)
	n, _, _ := extUninstallWitnessGetClassName.Call(hwnd, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	return syscall.UTF16ToString(name[:n])
}

func extUninstallWitnessDialogClass(hwnd uintptr) bool {
	class := extUninstallWitnessClass(hwnd)
	return class == "#32770" || class == "Chrome_WidgetWin_1"
}

func extUninstallWitnessButtonName(name string, candidates []string) bool {
	for _, candidate := range candidates {
		if strings.TrimSpace(name) == candidate {
			return true
		}
	}
	return false
}

func extUninstallWitnessHasPattern(patterns []string, wanted string) bool {
	for _, pattern := range patterns {
		if pattern == wanted {
			return true
		}
	}
	return false
}

func assertExtensionUninstallOwnerReady(t *testing.T, host *Host, ctx context.Context, shell Handle, owner uintptr, action string) error {
	t.Helper()
	isEnabled := syscall.NewLazyDLL("user32.dll").NewProc("IsWindowEnabled")
	enabled, _, _ := isEnabled.Call(owner)
	if enabled == 0 {
		return fmt.Errorf("owner_not_reenabled: hwnd=%d after %s", owner, action)
	}
	fmt.Printf("OWNER_WINDOW_READY action=%s hwnd=%d enabled=true\n", action, owner)
	if err := host.MouseMoveContext(ctx, shell, 20, 20, 0); err != nil {
		return fmt.Errorf("owner_input_not_accepted: %w", err)
	}
	fmt.Printf("OWNER_INPUT_ACCEPTED action=%s handle=%d route=cef_host_mouse_move_context\n", action, shell)
	return nil
}
