package jobfiles

import (
	"bytes"
	"encoding/json"
)

// unchangedLocked reports whether job is, apart from UpdatedAt, the envelope the
// index already holds for it: the caller is rewriting what is on disk. Only the
// built index is consulted (no file read under the lock); with no index the
// write goes ahead. The caller holds s.mu.
func (s *Store) unchangedLocked(job Job) bool {
	have, ok := s.active[job.ID]
	if !ok {
		return false
	}
	return have.Kind == job.Kind && have.Title == job.Title && have.State == job.State &&
		have.Cause == job.Cause && have.Owner == job.Owner && have.CreatedAt.Equal(job.CreatedAt) &&
		sameJSON(have.Body, job.Body)
}

// sameJSON compares two bodies by content: an index built from disk holds the
// file's indented form, a caller's body is compact.
func sameJSON(a, b []byte) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var ca, cb bytes.Buffer
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return false
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}
