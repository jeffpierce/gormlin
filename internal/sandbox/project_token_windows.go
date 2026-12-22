//go:build windows

package sandbox

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// tokenIsAppContainer is TokenIsAppContainer (winnt.h); x/sys has no name for it.
const tokenIsAppContainer = 29

// projectToken is Gormlin's own token with markerGroup held for deny only, the
// way a filtered administrator token holds Administrators. It has no
// restricting SIDs: with them Windows refuses the child's TLS credentials.
func projectToken() (windows.Token, error) {
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_ADJUST_DEFAULT, &tok); err != nil {
		return 0, fmt.Errorf("sandbox: open process token: %w", err)
	}
	defer tok.Close()
	attributes, err := markerAttributes(tok)
	if err != nil {
		return 0, err
	}
	if attributes&windows.SE_GROUP_ENABLED == 0 {
		// Closing the key with this marker would close it to every app
		// container of this user, not only to ours.
		return 0, errors.New("this Windows sign-in does not hold the group \"This Organization\" (" + markerGroup + "), which Project mode uses to keep commands from reading your environment variables in the registry")
	}
	marker, err := windows.StringToSid(markerGroup)
	if err != nil {
		return 0, err
	}
	disable := windows.SIDAndAttributes{Sid: marker}
	var out windows.Token
	if r, _, err := procCreateRestrictedToken.Call(uintptr(tok), 0, 1, uintptr(unsafe.Pointer(&disable)), 0, 0, 0, 0, uintptr(unsafe.Pointer(&out))); r == 0 {
		return 0, fmt.Errorf("sandbox: CreateRestrictedToken: %w", err)
	}
	return out, nil
}

// markerAttributes returns how tok holds markerGroup; zero when it does not.
func markerAttributes(tok windows.Token) (uint32, error) {
	groups, err := tok.GetTokenGroups()
	if err != nil {
		return 0, fmt.Errorf("sandbox: token groups: %w", err)
	}
	for _, g := range groups.AllGroups() {
		if g.Sid.String() == markerGroup {
			return g.Attributes, nil
		}
	}
	return 0, nil
}

// VerifyProjectProcess proves, before a Project child runs its first
// instruction, that Windows made it an app container that cannot answer the
// marker condition.
func VerifyProjectProcess(process windows.Handle) error {
	var tok windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &tok); err != nil {
		return fmt.Errorf("open the child's token: %w", err)
	}
	defer tok.Close()
	var container, size uint32
	if err := windows.GetTokenInformation(tok, tokenIsAppContainer, (*byte)(unsafe.Pointer(&container)), 4, &size); err != nil {
		return fmt.Errorf("query the child's app container: %w", err)
	}
	if container == 0 {
		return errors.New("Windows did not put the child in an app container")
	}
	attributes, err := markerAttributes(tok)
	if err != nil {
		return err
	}
	if attributes&windows.SE_GROUP_ENABLED != 0 {
		return errors.New("the child's token still answers for the user's environment key")
	}
	return nil
}
