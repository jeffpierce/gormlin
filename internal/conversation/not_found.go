package conversation

import "errors"

// errNotFound means the addressed in-process record, route or transcript entry
// does not exist. Callers test it with errors.Is and decide whether absence is
// a failure.
var errNotFound = errors.New("conversation: not found")
