package jobprocess

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// Windows SDK WinBase.h and winnt.h. The package policy opts out of ALL
// APPLICATION PACKAGES access and the token query confirms LPAC before resume.
const (
	attributeSecurityCapabilities = 0x00020009
	attributeApplicationPackages  = 0x0002000f
	applicationPackagesOptOut     = 1
	tokenAppContainerSID          = 31
)

var queryTokenSecurityAttributes = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQuerySecurityAttributesToken")

type securityCapabilities struct {
	packageSID   *windows.SID
	capabilities *windows.SIDAndAttributes
	count        uint32
	reserved     uint32
}

type lpacAttributes struct {
	security       securityCapabilities
	packagesPolicy uint32
	isLPAC         bool
}

func makeLPACAttributes(spec *seam.WindowsLPACLaunch) (*lpacAttributes, error) {
	if spec == nil {
		return nil, seam.WindowsProjectReadUnavailable("missing LPAC package SID")
	}
	sid, err := windows.StringToSid(spec.PackageSID)
	if err != nil {
		return nil, seam.WindowsProjectReadUnavailable(err.Error())
	}
	caps, err := sandbox.LPACCapabilities()
	if err != nil {
		return nil, seam.WindowsProjectReadUnavailable(err.Error())
	}
	return &lpacAttributes{
		security:       securityCapabilities{packageSID: sid, capabilities: &caps[0], count: uint32(len(caps))},
		packagesPolicy: applicationPackagesOptOut,
		isLPAC:         true,
	}, nil
}

func makeRegularAppContainerAttributes(spec *seam.WindowsLPACLaunch) (*lpacAttributes, error) {
	if spec == nil {
		return nil, seam.WindowsProjectReadUnavailable("missing AppContainer package SID")
	}
	sid, err := windows.StringToSid(spec.PackageSID)
	if err != nil {
		return nil, seam.WindowsProjectReadUnavailable(err.Error())
	}
	return &lpacAttributes{security: securityCapabilities{packageSID: sid}}, nil
}

func (a *lpacAttributes) apply(list *windows.ProcThreadAttributeListContainer) error {
	if err := list.Update(attributeSecurityCapabilities, unsafe.Pointer(&a.security), unsafe.Sizeof(a.security)); err != nil {
		return seam.WindowsProjectReadUnavailable(err.Error())
	}
	if a.isLPAC {
		if err := list.Update(attributeApplicationPackages, unsafe.Pointer(&a.packagesPolicy), unsafe.Sizeof(a.packagesPolicy)); err != nil {
			return seam.WindowsProjectReadUnavailable(err.Error())
		}
	}
	return nil
}

func (a *lpacAttributes) verify(process windows.Handle) error {
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	if a.isLPAC {
		if err := verifyLPACOptOut(token); err != nil {
			return err
		}
	} else if err := verifyRegularAppContainer(token); err != nil {
		return err
	}
	var size uint32
	var buffer [16]uintptr // TOKEN_APPCONTAINER_INFORMATION and maximum-length SID
	if err := windows.GetTokenInformation(token, tokenAppContainerSID, (*byte)(unsafe.Pointer(&buffer[0])), uint32(unsafe.Sizeof(buffer)), &size); err != nil {
		return fmt.Errorf("query AppContainer SID: %w", err)
	}
	sid := *(**windows.SID)(unsafe.Pointer(&buffer[0]))
	matches := sid != nil && sid.Equals(a.security.packageSID)
	runtime.KeepAlive(buffer)
	if !matches {
		return errors.New("Windows created an unexpected AppContainer package SID")
	}
	return nil
}

func verifyRegularAppContainer(token windows.Token) error {
	var isAppContainer uint32
	if err := windows.GetTokenInformation(token, 29, (*byte)(unsafe.Pointer(&isAppContainer)), uint32(unsafe.Sizeof(isAppContainer)), nil); err != nil {
		return fmt.Errorf("query AppContainer token: %w", err)
	}
	if isAppContainer != 1 {
		return errors.New("Windows did not create an AppContainer token")
	}
	// Absence of WIN://NOALLAPPPKG proves the regular AppContainer policy.
	if err := queryTokenSecurityAttributes.Find(); err != nil {
		return err
	}
	name, err := windows.NewNTUnicodeString("WIN://NOALLAPPPKG")
	if err != nil {
		return err
	}
	var buffer [512]uintptr
	var size uint32
	status, _, _ := queryTokenSecurityAttributes.Call(uintptr(token), uintptr(unsafe.Pointer(name)), 1,
		uintptr(unsafe.Pointer(&buffer[0])), unsafe.Sizeof(buffer), uintptr(unsafe.Pointer(&size)))
	if status == 0xC0000225 { // STATUS_NOT_FOUND
		return nil
	}
	if status != 0 {
		return fmt.Errorf("query AppContainer package policy: %w", windows.NTStatus(status))
	}
	if *(*uint32)(unsafe.Add(unsafe.Pointer(&buffer[0]), 4)) != 0 {
		return errors.New("Windows applied the LPAC package opt-out to a regular AppContainer")
	}
	return nil
}

func verifyLPACOptOut(token windows.Token) error {
	if err := queryTokenSecurityAttributes.Find(); err != nil {
		return err
	}
	name, err := windows.NewNTUnicodeString("WIN://NOALLAPPPKG")
	if err != nil {
		return err
	}
	// TOKEN_SECURITY_ATTRIBUTES_INFORMATION begins with Version, Reserved,
	// and AttributeCount. We only need the count for this single named claim.
	var buffer [512]uintptr
	var size uint32
	status, _, _ := queryTokenSecurityAttributes.Call(uintptr(token), uintptr(unsafe.Pointer(name)), 1,
		uintptr(unsafe.Pointer(&buffer[0])), unsafe.Sizeof(buffer), uintptr(unsafe.Pointer(&size)))
	if status != 0 {
		return fmt.Errorf("query LPAC token opt-out: %w", windows.NTStatus(status))
	}
	if *(*uint32)(unsafe.Add(unsafe.Pointer(&buffer[0]), 4)) != 1 {
		return errors.New("Windows did not apply the AppContainer package opt-out")
	}
	return nil
}
