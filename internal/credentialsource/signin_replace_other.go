//go:build !windows

package credentialsource

import "os"

func replaceSignInFile(source, destination string) error {
	return os.Rename(source, destination)
}
