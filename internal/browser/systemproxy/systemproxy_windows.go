package systemproxy

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winhttp         = windows.NewLazySystemDLL("winhttp.dll")
	readUserProxy   = winhttp.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	detectScriptURL = winhttp.NewProc("WinHttpDetectAutoProxyConfigUrl")
	globalFree      = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
)

// userProxy is WINHTTP_CURRENT_USER_IE_PROXY_CONFIG, which Chromium reads too.
type userProxy struct {
	autoDetect            int32
	script, proxy, bypass *uint16
}

const (
	detectByDHCPAndDNS = 1 | 2
	errNothingDetected = windows.Errno(12180) // ERROR_WINHTTP_AUTODETECTION_FAILED
)

func configured() (string, error) {
	var user userProxy
	if ok, _, err := readUserProxy.Call(uintptr(unsafe.Pointer(&user))); ok == 0 {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return "", nil
		}
		return "", fmt.Errorf("WinHttpGetIEProxyConfigForCurrentUser: %w", err)
	}
	for _, text := range []*uint16{user.script, user.proxy, user.bypass} {
		if text != nil {
			defer func() { _, _, _ = globalFree.Call(uintptr(unsafe.Pointer(text))) }()
		}
	}
	if user.script != nil && *user.script != 0 {
		return "script", nil
	}
	if user.proxy != nil && *user.proxy != 0 {
		return "fixed", nil
	}
	if user.autoDetect == 0 {
		return "", nil
	}
	// "Automatically detect settings" is on for many people whose network names
	// no proxy. Chromium looks for one the same way and else connects directly.
	var found *uint16
	if ok, _, err := detectScriptURL.Call(detectByDHCPAndDNS, uintptr(unsafe.Pointer(&found))); ok == 0 {
		if errors.Is(err, errNothingDetected) {
			return "", nil
		}
		return "", fmt.Errorf("WinHttpDetectAutoProxyConfigUrl: %w", err)
	}
	if found != nil {
		_, _, _ = globalFree.Call(uintptr(unsafe.Pointer(found)))
	}
	return "network", nil
}
