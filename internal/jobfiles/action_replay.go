package jobfiles

import (
	"context"
	"encoding/json"
)

// AcquireActionReplayKey serializes only simultaneous attempts with the same
// principal and command. The lease ends with admission and carries no retained
// records; unrelated controls never wait for a global history scan.
func (s *Store) AcquireActionReplayKey(ctx context.Context, principal, command string) (func(), error) {
	finish, err := s.beginUse()
	if err != nil {
		return nil, err
	}
	admitted := false
	defer func() {
		if !admitted {
			finish()
		}
	}()
	raw, _ := json.Marshal([2]string{principal, command})
	key := string(raw)
	for {
		s.replayMu.Lock()
		if s.replayKeys == nil {
			s.replayKeys = make(map[string]chan struct{})
		}
		if previous := s.replayKeys[key]; previous != nil {
			s.replayMu.Unlock()
			select {
			case <-previous:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		done := make(chan struct{})
		s.replayKeys[key] = done
		s.replayMu.Unlock()
		admitted = true
		return func() {
			s.replayMu.Lock()
			if s.replayKeys[key] == done {
				delete(s.replayKeys, key)
				close(done)
			}
			s.replayMu.Unlock()
			finish()
		}, nil
	}
}

// InventoryVersion is an in-process stability stamp for streaming a retained
// job inventory. Reading it joins with any current create, archive or delete.
func (s *Store) InventoryVersion() uint64 {
	finish, err := s.beginUse()
	if err != nil {
		return 0
	}
	defer finish()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inventoryVersion
}
