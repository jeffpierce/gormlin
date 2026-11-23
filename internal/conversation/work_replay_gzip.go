package conversation

import "os"

// openReplayFile opens the transcript at a work-replay placement path for reading. The work-replay readers
// scan by offset up to a length, so an archived compressed transcript is read through its expanded copy
// (transcript_gzip.go expandedTranscript); the placement path stays the compressed file's, which is what
// the pin and the placement checks name.
func openReplayFile(path string) (*os.File, error) {
	if isGzipPath(path) {
		expanded, err := expandedTranscript(path)
		if err != nil {
			return nil, err
		}
		path = expanded
	}
	return os.Open(path)
}
