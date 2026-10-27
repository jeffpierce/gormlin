package conversation

import (
	"context"
	"sync"
)

var (
	acceptedAtMu sync.Mutex
	acceptedAt   = map[string]string{}
)

// recordOperationAcceptedAt retains the admission timestamp of an in-flight
// operation. Admission calls it once; the first value wins.
func recordOperationAcceptedAt(operationID, at string) {
	acceptedAtMu.Lock()
	defer acceptedAtMu.Unlock()
	if _, ok := acceptedAt[operationID]; !ok {
		acceptedAt[operationID] = at
	}
}

// operationAcceptedAtTx returns the original admission timestamp recorded by
// recordOperationAcceptedAt. An operation whose admission this process never
// saw (for example one recovered from a transcript) takes the terminal write time.
func operationAcceptedAtTx(_ context.Context, operationID, terminalAt string) (string, error) {
	acceptedAtMu.Lock()
	defer acceptedAtMu.Unlock()
	if at, ok := acceptedAt[operationID]; ok {
		return at, nil
	}
	return terminalAt, nil
}
