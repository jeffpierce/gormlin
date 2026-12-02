package readsnap

// Epochs close the race between a fresh read's walk and its Put: a tab can
// navigate after the walk finished but before the snapshot is stored, and the
// Invalidate for that navigation then runs before the Put inserts the old
// document. A read captures Epoch() before it walks and passes it as
// PutRequest.Epoch; Put refuses (cursor_stale with the invalidation's reason)
// when the owner was invalidated after the capture. Epoch 0 is unchecked, so
// callers that do not capture one keep working unchanged.

// maxEpochMarks bounds the per-owner invalidation marks. When the map is full
// it is cleared and the floor rises to the current epoch: any read captured
// before the clear is refused conservatively (reason unknown), never served.
const maxEpochMarks = 4096

type epochMark struct {
	epoch  uint64
	reason StaleReason
}

type epochBook struct {
	gen   uint64
	floor uint64
	marks map[string]epochMark
}

// Epoch is the token a fresh read captures before its walk (never 0).
func (s *Store) Epoch() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epochs.gen + 1
}

// markInvalidatedLocked records that owner was invalidated now: every token
// captured before this call is out of date for owner.
func (s *Store) markInvalidatedLocked(owner string, reason StaleReason) {
	b := &s.epochs
	b.gen++
	if b.marks == nil || len(b.marks) >= maxEpochMarks {
		if b.marks != nil {
			s.log.Debug("browser read epoch marks cleared", "module", "browser", "component", "readsnap",
				"marks", len(b.marks), "floor", b.gen+1)
			b.floor = b.gen + 1
		}
		b.marks = map[string]epochMark{}
	}
	b.marks[owner] = epochMark{epoch: b.gen + 1, reason: reason}
}

// epochStaleLocked refuses a Put whose captured epoch predates the owner's
// last invalidation (or the floor). Nil when unchecked or current.
func (s *Store) epochStaleLocked(owner string, epoch uint64) *Error {
	if epoch == 0 {
		return nil
	}
	b := &s.epochs
	if epoch < b.floor {
		return &Error{Code: CodeCursorStale, Reason: string(ReasonUnknown)}
	}
	if m, ok := b.marks[owner]; ok && m.epoch > epoch {
		return &Error{Code: CodeCursorStale, Reason: string(m.reason)}
	}
	return nil
}
