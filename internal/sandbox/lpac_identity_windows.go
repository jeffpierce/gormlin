package sandbox

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	createAppContainerProfile = windows.NewLazySystemDLL("userenv.dll").NewProc("CreateAppContainerProfile")
	deleteAppContainerProfile = windows.NewLazySystemDLL("userenv.dll").NewProc("DeleteAppContainerProfile")
	deriveCapabilitySIDs      = windows.NewLazySystemDLL("kernelbase.dll").NewProc("DeriveCapabilitySidsFromName")
)

// An unpackaged host needs a registered profile to launch an AppContainer.
// Each job gets a disposable profile and SID, retired together with its ACEs.
func newLPACProfile() (*windows.SID, func() error, error) {
	if err := createAppContainerProfile.Find(); err != nil {
		return nil, nil, err
	}
	if err := deleteAppContainerProfile.Find(); err != nil {
		return nil, nil, err
	}
	var id [16]byte
	rand.Read(id[:])
	profile := "GormlinExec" + hex.EncodeToString(id[:])
	name := windows.StringToUTF16Ptr(profile)
	var sid *windows.SID
	hr, _, _ := createAppContainerProfile.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(name)), 0, 0, uintptr(unsafe.Pointer(&sid)))
	if hr != 0 {
		return nil, nil, fmt.Errorf("create AppContainer profile: HRESULT %#x", uint32(hr))
	}
	defer windows.FreeSid(sid)
	release := func() error {
		hr, _, _ := deleteAppContainerProfile.Call(uintptr(unsafe.Pointer(name)))
		if hr != 0 {
			return fmt.Errorf("delete AppContainer profile %s: HRESULT %#x", profile, uint32(hr))
		}
		return nil
	}
	copied, err := sid.Copy()
	if err != nil {
		return nil, nil, errors.Join(err, release())
	}
	return copied, release, nil
}

// LPACCapabilities builds the security-capabilities attribute for jobprocess.
// Only registryRead and the standard network capabilities are enabled.
func LPACCapabilities() ([]windows.SIDAndAttributes, error) {
	return lpacCapabilities()
}

var lpacCapabilities = sync.OnceValues(func() ([]windows.SIDAndAttributes, error) {
	if err := deriveCapabilitySIDs.Find(); err != nil {
		return nil, err
	}
	var caps []windows.SIDAndAttributes
	for _, name := range []string{"registryRead", "internetClient", "internetClientServer", "privateNetworkClientServer"} {
		sids, err := capabilitySIDs(name)
		if err != nil {
			return nil, fmt.Errorf("LPAC capability %s: %w", name, err)
		}
		for _, sid := range sids {
			caps = append(caps, windows.SIDAndAttributes{Sid: sid, Attributes: windows.SE_GROUP_ENABLED})
		}
	}
	return caps, nil
})

func capabilitySIDs(name string) ([]*windows.SID, error) {
	var groups, caps **windows.SID
	var groupCount, capCount uint32
	ptr := windows.StringToUTF16Ptr(name)
	ok, _, err := deriveCapabilitySIDs.Call(uintptr(unsafe.Pointer(ptr)), uintptr(unsafe.Pointer(&groups)),
		uintptr(unsafe.Pointer(&groupCount)), uintptr(unsafe.Pointer(&caps)), uintptr(unsafe.Pointer(&capCount)))
	if ok == 0 {
		return nil, err
	}
	defer freeCapabilitySIDs(groups, groupCount)
	defer freeCapabilitySIDs(caps, capCount)
	if capCount == 0 {
		return nil, fmt.Errorf("no capability SID returned")
	}
	out := make([]*windows.SID, 0, capCount)
	for _, sid := range unsafe.Slice(caps, capCount) {
		copy, err := sid.Copy()
		if err != nil {
			return nil, err
		}
		out = append(out, copy)
	}
	return out, nil
}

func freeCapabilitySIDs(array **windows.SID, count uint32) {
	for _, sid := range unsafe.Slice(array, count) {
		windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(sid))))
	}
	windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(array))))
}
