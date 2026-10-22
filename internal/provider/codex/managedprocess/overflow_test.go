package managedprocess

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

func TestOverflowLogDistinguishesPayloadFromQueue(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		fill       bool
		payload    []byte
	}{
		{name: "payload", want: "event_payload_exceeded", payload: []byte(strings.Repeat("x", appserver.MaxFrameBytes+1))},
		{name: "queue", want: "event_queue_full", fill: true, payload: []byte(`{}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			p := &Process{events: make(chan Event, 1), failed: make(chan struct{}), log: slog.New(slog.NewJSONHandler(&output, nil))}
			if tc.fill {
				if !p.enqueueRequest("item/started", json.RawMessage(`{}`), false, false, "", nil) {
					t.Fatal("could not fill event queue")
				}
			}
			if p.enqueueRequest("item/started", tc.payload, false, false, "", nil) {
				t.Fatal("overflowing event was accepted")
			}
			line := output.String()
			if !strings.Contains(line, `"overflow_reason":"`+tc.want+`"`) || !strings.Contains(line, `"method":"item/started"`) {
				t.Fatalf("missing bounded overflow diagnosis: %s", line)
			}
			if strings.Contains(line, "xxxxx") {
				t.Fatalf("event content leaked into log: %s", line)
			}
			if tc.fill {
				queued := <-p.events
				queued.Release()
			}
		})
	}
}

func TestFrameSizedEventStaysBudgetedAcrossQueueClone(t *testing.T) {
	p := &Process{events: make(chan Event, 1), failed: make(chan struct{}), log: slog.Default()}
	params := json.RawMessage(strings.Repeat("x", 702651))
	if !p.enqueueRequest("item/started", params, false, false, "", nil) {
		t.Fatal("reported image-history event size was refused")
	}
	event := <-p.events
	alias := event
	clone, ok := event.Clone()
	if !ok {
		t.Fatal("active event could not be cloned")
	}
	event.Release()
	if _, ok := alias.Clone(); ok {
		t.Fatal("clone after release resurrected the event lease")
	}
	p.eventMu.Lock()
	queued := p.eventBytes
	p.eventMu.Unlock()
	if queued != len(params) {
		t.Fatalf("queue clone lost the frame budget: got=%d want=%d", queued, len(params))
	}
	clone.Release()
	p.eventMu.Lock()
	queued = p.eventBytes
	p.eventMu.Unlock()
	if queued != 0 {
		t.Fatalf("payload budget was not released: got=%d", queued)
	}
}

func TestOutstandingPayloadBudgetIsBounded(t *testing.T) {
	p := &Process{}
	ref := p.reserveEventBytes(maxQueuedEventBytes)
	if ref == nil {
		t.Fatal("could not reserve the configured payload budget")
	}
	if p.reserveEventBytes(1) != nil {
		t.Fatal("outstanding event payload budget was exceeded")
	}
	(&Event{ref: ref}).Release()
	p.eventMu.Lock()
	queued := p.eventBytes
	p.eventMu.Unlock()
	if queued != 0 {
		t.Fatalf("released payload budget remained charged: %d", queued)
	}
}

func TestFailedOpenQueueDrainReleasesPayloadReservations(t *testing.T) {
	p := &Process{events: make(chan Event, 2), failed: make(chan struct{}), log: slog.Default()}
	if !p.enqueueRequest("item/started", json.RawMessage(`{"id":"bounded"}`), false, false, "", nil) {
		t.Fatal("could not queue startup observation")
	}
	p.releaseQueuedEvents()
	p.eventMu.Lock()
	queued := p.eventBytes
	p.eventMu.Unlock()
	if queued != 0 || len(p.events) != 0 || p.enqueueRequest("item/started", json.RawMessage(`{}`), false, false, "", nil) {
		t.Fatalf("failed-open drain left an event lease: bytes=%d depth=%d", queued, len(p.events))
	}
}
