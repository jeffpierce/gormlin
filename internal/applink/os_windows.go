package applink

import (
	"fmt"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Values from shlwapi.h, documented at
// https://learn.microsoft.com/windows/win32/api/shlwapi/nf-shlwapi-assocquerystringw
const (
	assocfIsProtocol        = 0x00001000
	assocfInitIgnoreUnknown = 0x00000400
	assocstrFriendlyAppName = 4
	assocstrProgID          = 20
	// HRESULT_FROM_WIN32(ERROR_NO_ASSOCIATION): nothing is registered for the scheme.
	hresultNoAssociation = 0x80070483
	handlerNameChars     = 512
	// The ProgID Windows reports for a scheme it knows but no application
	// has claimed (mailto with no mail program): its handler is the shell's
	// "Pick an app" chooser, not an application. Observed on Windows 11
	// 26200 for mailto and tel; vscode, zoommtg, steam and Store apps
	// (ms-settings) report their own ProgID.
	progIDUndecided = "Undecided"
)

var procAssocQueryStringW = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")

// assocQuery reads one association string of the protocol handler for scheme.
func assocQuery(scheme string, which uintptr) (value string, found bool, err error) {
	proto, err := windows.UTF16PtrFromString(scheme)
	if err != nil {
		return "", false, fmt.Errorf("applink: scheme: %w", err)
	}
	var buf [handlerNameChars]uint16
	count := uint32(handlerNameChars)
	hr, _, _ := procAssocQueryStringW.Call(
		assocfIsProtocol|assocfInitIgnoreUnknown,
		which,
		uintptr(unsafe.Pointer(proto)),
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&count)),
	)
	switch uint32(hr) {
	case 0:
	case hresultNoAssociation:
		return "", false, nil
	default:
		return "", false, fmt.Errorf("applink: AssocQueryStringW(%d) for %q returned HRESULT 0x%08x", which, scheme, uint32(hr))
	}
	return string(utf16.Decode(buf[:nulTerminated(buf[:])])), true, nil
}

// handler reads the ProgID and the friendly name of the protocol handler for
// scheme. A Store application has no executable path, so the ProgID decides.
func handler(scheme string) (app string, found bool, err error) {
	progID, found, err := assocQuery(scheme, assocstrProgID)
	if err != nil || !found || progID == progIDUndecided {
		return "", false, err
	}
	name, found, err := assocQuery(scheme, assocstrFriendlyAppName)
	if err != nil || !found {
		return "", false, err
	}
	if name == "" {
		return "", false, fmt.Errorf("applink: empty application name for %q", scheme)
	}
	return name, true, nil
}

// nulTerminated returns the length of s up to its first NUL, or len(s).
func nulTerminated(s []uint16) int {
	for i, c := range s {
		if c == 0 {
			return i
		}
	}
	return len(s)
}

// open shows rawURL through the shell, which starts the registered application.
func open(rawURL string) error {
	file, err := windows.UTF16PtrFromString(rawURL)
	if err != nil {
		return fmt.Errorf("applink: URL: %w", err)
	}
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return fmt.Errorf("applink: verb: %w", err)
	}
	if err := windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("applink: ShellExecute: %w", err)
	}
	return nil
}
