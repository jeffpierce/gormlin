package conversation

import (
	"time"
)

// sourceRefAbsent reports, without parsing the conversation's transcript,
// that no line of it can carry sourceRef as an inbox item's source reference.
// It is the negative answer of wakeBySourceRef: a user message is committed
// with the inbox items it was sent with, so a file that does not hold the
// reference's bytes anywhere holds no such item. transcriptMentions answers
// "may hold" for everything it cannot be sure of (a reference JSON would write
// escaped, a file it cannot read, a missing file), and then the caller parses.
// The caller holds the conversation's state lock.
func (f *TranscriptFiles) sourceRefAbsent(conversationID, sourceRef string) (bool, error) {
	path, _, err := f.path(conversationID)
	if err != nil {
		return false, err
	}
	started := time.Now()
	var size int64
	if info, statErr := statTranscript(path); statErr == nil {
		size = info.Size()
	}
	if transcriptMentions(path, sourceRef) {
		return false, nil
	}
	noteTranscriptRead("wake_by_source", readAvoided, "prefilter", size, time.Since(started))
	return true, nil
}
