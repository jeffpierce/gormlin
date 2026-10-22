package codex

import (
	"bytes"
	"context"
	"encoding/json"
)

type hostMCPReceipt struct {
	epoch     uint64
	cancelled bool
	sequence  uint64
	waiters   map[uint64]context.CancelFunc
}

func (s *hostMCPServer) registerCancel(session string, id []byte, cancel context.CancelFunc) func() {
	key := hostMCPRequestKey(session, id)
	s.mu.Lock()
	receipt := s.requests[key] // claimRequest precedes registration.
	receipt.sequence++
	sequence := receipt.sequence
	if receipt.waiters == nil {
		receipt.waiters = make(map[uint64]context.CancelFunc)
	}
	receipt.waiters[sequence] = cancel
	cancelled := receipt.cancelled
	s.mu.Unlock()
	if cancelled {
		cancel()
	}
	return func() {
		s.mu.Lock()
		delete(receipt.waiters, sequence)
		s.mu.Unlock()
	}
}

func (s *hostMCPServer) cancelRequest(session string, params json.RawMessage, epoch uint64) {
	var notification struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(params, &notification) != nil || len(notification.RequestID) == 0 || bytes.Equal(bytes.TrimSpace(notification.RequestID), []byte("null")) {
		return
	}
	key := hostMCPRequestKey(session, notification.RequestID)
	s.mu.Lock()
	receipt := s.requests[key]
	if receipt == nil {
		receipt = &hostMCPReceipt{epoch: epoch}
		s.requests[key] = receipt
	}
	receipt.cancelled = true
	var callbacks []context.CancelFunc
	for _, cancel := range receipt.waiters {
		callbacks = append(callbacks, cancel)
	}
	s.mu.Unlock()
	for _, cancel := range callbacks {
		cancel()
	}
}
