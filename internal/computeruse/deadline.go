package computeruse

import (
	"time"
	"unicode/utf16"
)

// UIA providers retain the short deadline. Text entry has additional bounded
// time for the target to consume Unicode packets; operator Stop still cancels
// and terminates its helper immediately, independent of this deadline.
func requestDeadline(req Request) time.Duration {
	if req.Action != "type_text" {
		return workerDefaultDeadline
	}
	return workerDefaultDeadline + time.Duration(min(len(utf16.Encode([]rune(req.Text))), 8192))*30*time.Millisecond
}
