package seam

import "errors"

// ErrInboxSuccessorChanged means the requested admission made no write because
// its process-local rollover record already names a committed successor.
var ErrInboxSuccessorChanged = errors.New("inbox destination has a committed successor")
