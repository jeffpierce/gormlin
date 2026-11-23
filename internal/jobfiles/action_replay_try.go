package jobfiles

import (
	"context"
	"encoding/json"
)

// TryAcquireActionReplayKey claims one (principal, command) key for the caller
// without waiting inside a reentrant callback. The caller must not discard
// work merely because another owner is present. Job controls (cancel, move,
// fence) do not use it: their command ids are minted per call and replay is
// found in the target job's own action journal. Its remaining caller is the
// goal child-wake coalescer.
func (s *Store) TryAcquireActionReplayKey(ctx context.Context, principal, command string) (func(), bool, error) {
	finish, err := s.beginUse()
	if err != nil {
		return nil, false, err
	}
	admitted := false
	defer func() {
		if !admitted {
			finish()
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	raw, _ := json.Marshal([2]string{principal, command})
	key := string(raw)
	s.replayMu.Lock()
	defer s.replayMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if s.replayKeys == nil {
		s.replayKeys = make(map[string]chan struct{})
	}
	if s.replayKeys[key] != nil {
		return nil, false, nil
	}
	done := make(chan struct{})
	s.replayKeys[key] = done
	admitted = true
	return func() {
		s.replayMu.Lock()
		if s.replayKeys[key] == done {
			delete(s.replayKeys, key)
			close(done)
		}
		s.replayMu.Unlock()
		finish()
	}, true, nil
}
