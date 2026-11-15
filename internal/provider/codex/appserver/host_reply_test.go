package appserver

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestHostReplyBackpressureObservation(t *testing.T) {
	c := &Conn{done: make(chan struct{}), deferredWrite: make(chan deferredWrite, 1), rejectionWrite: make(chan deferredWrite, 1), deferredLimit: 1}
	defer close(c.done)
	for n := 0; n < 140; n++ {
		reply, ok := c.reserveHostToolCall(json.RawMessage(fmt.Sprint(n)))
		if !ok {
			t.Fatalf("host reservation %d rejected", n)
		}
		reply.reply(map[string]any{"synthetic": true}, nil)
		reply.reply(nil, nil) // Must not enqueue a duplicate.
	}
	for n := 0; n < 140; n++ {
		select {
		case <-c.deferredWrite:
		case <-time.After(5 * time.Second):
			t.Fatal("accepted host reply lost")
		}
	}
	if len(c.deferredWrite) != 0 {
		t.Fatal("duplicate reply")
	}
	if _, ok := c.reserveToolCall(json.RawMessage(`1000`)); !ok {
		t.Fatal("host work consumed authentication budget")
	}
	if _, ok := c.reserveToolCall(json.RawMessage(`1001`)); ok {
		t.Fatal("non-host bound weakened")
	}
}
