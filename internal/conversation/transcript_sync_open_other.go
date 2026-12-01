//go:build !windows

package conversation

import "os"

func openTranscriptSyncFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR, 0)
}
