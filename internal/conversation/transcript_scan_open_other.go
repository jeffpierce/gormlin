//go:build !windows

package conversation

import "os"

func openTranscriptScanFile(path string) (*os.File, error) { return os.Open(path) }
