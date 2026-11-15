//go:build windows

package shell

import (
	"context"
	"fmt"
	"unsafe"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

var (
	procCEFGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procCEFGetGUIThreadInfo         = user32.NewProc("GetGUIThreadInfo")
)

// guiThreadInfo is the Win32 GUITHREADINFO layout on 64-bit Windows.
type guiThreadInfo struct {
	Size      uint32
	Flags     uint32
	Active    uintptr
	Focus     uintptr
	Capture   uintptr
	MenuOwner uintptr
	MoveSize  uintptr
	Caret     uintptr
	CaretRect rect
}

// FocusCEFShell requests native shell focus and checks its OS window readback.
// CEF Views and classic content share a parent; an unclassified descendant
// cannot identify the CEF key recipient. Use the bounded ingress trace for that.
func (s *Shell) FocusCEFShell(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s || a.shellHandle == 0 {
		return fmt.Errorf("shell: CEF shell focus unavailable before attachment")
	}
	foreground, _, _ := procGetForegroundWindow.Call()
	if foreground != uintptr(s.hwnd) {
		return fmt.Errorf("shell: CEF shell focus refused because host is not foreground")
	}
	if err := a.host.FocusShellContext(ctx, a.shellHandle); err != nil {
		return fmt.Errorf("shell: CEF shell focus request: %w", err)
	}
	snapshot, err := s.readFocusSnapshot(ctx, a)
	if err != nil {
		return fmt.Errorf("shell: CEF shell focus readback: %w", err)
	}
	match := snapshot.Foreground == "true" && snapshot.ContentFocused != "true" &&
		(snapshot.FocusedWindow == "top_level" || snapshot.FocusedWindow == "shell_view" || snapshot.FocusedWindow == "shell_descendant_unclassified") &&
		(snapshot.ShellViewFocused == "unavailable" || snapshot.ShellViewFocused == "true")
	s.logReceipt("shell.cef.focus", "shell_handle", a.shellHandle,
		"cef_window_hwnd", snapshot.CEFWindowHWND, "shell_browser_hwnd", snapshot.ShellBrowserHWND,
		"content_hwnd", snapshot.ContentHWND, "focused_hwnd", snapshot.FocusedHWND,
		"os_window_confirmed", match, "content_focused", snapshot.ContentFocused == "true",
		"focused_hwnd_class", snapshot.FocusedWindow, "content_focus_readback", snapshot.ContentFocused,
		"shell_browser_focused", snapshot.ShellBrowserFocused,
		"shell_view_confirmed", snapshot.ShellViewFocused)
	if !match {
		return fmt.Errorf("shell: CEF focus readback did not land in shell window")
	}
	return nil
}

// ReadFocusSnapshot classifies current native keyboard focus without
// requesting or changing focus. It is used by bounded shell UI diagnostics.
func (s *Shell) ReadFocusSnapshot(ctx context.Context) (FocusSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return FocusSnapshot{}, err
	}
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s || a.shellHandle == 0 {
		return FocusSnapshot{}, fmt.Errorf("shell: CEF focus observation unavailable before attachment")
	}
	return s.readFocusSnapshot(ctx, a)
}

func (s *Shell) readFocusSnapshot(ctx context.Context, a *cefAttachment) (FocusSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return FocusSnapshot{}, err
	}
	threadID, _, callErr := procCEFGetWindowThreadProcessID.Call(uintptr(s.hwnd), 0)
	if threadID == 0 {
		return FocusSnapshot{}, fmt.Errorf("shell: CEF shell thread ID unavailable: %w", callErr)
	}
	info := guiThreadInfo{Size: uint32(unsafe.Sizeof(guiThreadInfo{}))}
	ok, _, callErr := procCEFGetGUIThreadInfo.Call(threadID, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return FocusSnapshot{}, fmt.Errorf("shell: CEF shell focus readback failed: %w", callErr)
	}
	content := uintptr(s.cefChildHWND.Load())
	contentFocused := "unavailable"
	if content != 0 {
		contentFocused = "false"
		underContent, _, _ := procIsChild.Call(content, info.Focus)
		if info.Focus == content || underContent != 0 {
			contentFocused = "true"
		}
	}
	shellBrowser, shellErr := a.host.ShellWindowHandle(ctx, a.shellHandle)
	shellViewFocused := "unavailable"
	if shellErr == nil && shellBrowser != 0 && shellBrowser != uintptr(s.hwnd) {
		shellViewFocused = "false"
		underShell, _, _ := procIsChild.Call(shellBrowser, info.Focus)
		if info.Focus == shellBrowser || underShell != 0 {
			shellViewFocused = "true"
		}
	}
	foreground, _, _ := procGetForegroundWindow.Call()
	focusClass := "other"
	if info.Focus == 0 {
		focusClass = "none"
	} else if contentFocused == "true" {
		focusClass = "content"
	} else if shellViewFocused == "true" {
		focusClass = "shell_view"
	} else if info.Focus == uintptr(s.hwnd) {
		focusClass = "top_level"
	} else {
		insideWindow, _, _ := procIsChild.Call(uintptr(s.hwnd), info.Focus)
		if insideWindow != 0 {
			focusClass = "shell_descendant_unclassified"
		}
	}
	return FocusSnapshot{Readback: "observed", Foreground: boolText(foreground == uintptr(s.hwnd)),
		FocusedWindow: focusClass, ContentFocused: contentFocused, ShellViewFocused: shellViewFocused,
		ShellBrowserFocused: shellViewFocused == "true", CEFWindowHWND: fmt.Sprintf("0x%X", uintptr(s.hwnd)),
		ShellBrowserHWND: fmt.Sprintf("0x%X", uintptr(shellBrowser)), ContentHWND: fmt.Sprintf("0x%X", content),
		FocusedHWND: fmt.Sprintf("0x%X", info.Focus)}, nil
}

func boolText(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

// CEFShellHandle is a read-only lookup for the shared event dispatcher and
// future PageChannel bridge. The handle alone carries no bridge authority.
func (s *Shell) CEFShellHandle() (cef.Handle, bool) {
	attachMu.Lock()
	defer attachMu.Unlock()
	if attachment == nil || attachment.shell != s {
		return 0, false
	}
	return attachment.shellHandle, true
}

func (s *Shell) FocusAddress(ctx context.Context) error { return s.FocusCEFShell(ctx) }
