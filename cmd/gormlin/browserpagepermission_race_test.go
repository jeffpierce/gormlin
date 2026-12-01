package main

import (
	"bytes"
	"errors"
	"log/slog"
	"sync"
	"testing"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

func TestConcurrentPermissionRecoveryUpdatesAndAnswerLogging(t *testing.T) {
	b := newBrowserWiring(Gate{}, nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	req := cef.PagePermissionRequest{RequestID: 99, Origin: "https://example.test", Names: []string{"geolocation"}}
	if !b.admitPagePermissionOperation(req, cef.Handle(1)) {
		t.Fatal("permission admission refused")
	}
	b.pageAccess.operationMu.Lock()
	op := b.pageAccess.operations[99]
	op.ingressPending = false
	b.pageAccess.operationMu.Unlock()

	const updates = 2000
	var workers sync.WaitGroup
	workers.Add(1)
	go func() {
		defer workers.Done()
		for i := 0; i < updates; i++ {
			b.pageAccess.operationMu.Lock()
			if i%2 == 0 {
				op.recovery = "retrying"
			} else {
				op.recovery = "releasing"
			}
			b.pageAccess.operationMu.Unlock()
		}
	}()

	for i := 0; i < updates; i++ {
		b.finishPagePermissionAnswer(op, cef.PagePermissionAnswerObservation{
			Callback: cef.PagePermissionCallbackUnknown,
		}, errors.New("readback unavailable"))
	}
	workers.Wait()
}
