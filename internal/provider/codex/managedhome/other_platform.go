//go:build !windows && !unix

package managedhome

import (
	"io"
)

var unsupportedManagedHome = resourceFailure("unsupported_platform")

func managedRoot(string, bool) error          { return unsupportedManagedHome }
func secureDirectory(string, bool) error      { return unsupportedManagedHome }
func secureEntry(string) error                { return unsupportedManagedHome }
func openExclusive(string) (io.Closer, error) { return nil, unsupportedManagedHome }
func atomicWrite(string, []byte, bool) error  { return unsupportedManagedHome }
func processGone(int) (bool, error)           { return false, unsupportedManagedHome }
func emptyCoordinationLock(io.Closer) error   { return unsupportedManagedHome }
func syncInitializedDirectory(string) error   { return unsupportedManagedHome }
func observeHomeDirectory(string) (directoryIdentity, error) {
	return directoryIdentity{}, unsupportedManagedHome
}
