//go:build !windows

package conversation

import "os"

func openArtifactTranscriptFile(path string) (*os.File, error) { return os.Open(path) }
