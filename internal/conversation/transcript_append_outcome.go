package conversation

import (
	"errors"
	"fmt"
)

// TranscriptAppendError names the conversation and entry of an append that
// failed. A failed write is cut back out of the file (transcript_append_write.go),
// so the caller's retry is a plain new append; a Sync that failed after the
// write is not an error at all.
type TranscriptAppendError struct {
	ConversationID string
	EntryID        string
	Err            error
}

func (e *TranscriptAppendError) Error() string {
	return fmt.Sprintf("append transcript %s entry %s: %v", e.ConversationID, e.EntryID, e.Err)
}
func (e *TranscriptAppendError) Unwrap() error { return e.Err }

func syncTranscript(path string) error {
	file, err := openTranscriptSyncFile(path)
	if err != nil {
		return err
	}
	err = transcriptFileSync(file)
	return errors.Join(err, file.Close())
}
