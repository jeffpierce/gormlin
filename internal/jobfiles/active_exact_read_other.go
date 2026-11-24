//go:build !windows

package jobfiles

import "os"

func openExactEnvelope(name string) (*os.File, error) {
	return os.Open(name)
}
