//go:build windows || darwin || linux

package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type pageStateHostStub struct {
	active   bool
	closing  chan struct{}
	closed   chan struct{}
	messages []string
}

func (h *pageStateHostStub) PostShellMessage(_ context.Context, _ cef.Handle, message string, _ seam.ModuleName) error {
	if !h.active {
		return cef.ErrShellNotReady
	}
	h.messages = append(h.messages, message)
	return nil
}

func (h *pageStateHostStub) WindowClosing() <-chan struct{} { return h.closing }
func (h *pageStateHostStub) WindowClosed() <-chan struct{}  { return h.closed }

func TestConfigFileStatusDefersBeforeActivationAndReplaysLatestOnce(t *testing.T) {
	host := &pageStateHostStub{closing: make(chan struct{}), closed: make(chan struct{})}
	state := new(cefPageState)
	var receipts []string
	receipt := func(name string, _ ...any) { receipts = append(receipts, name) }

	for sequence := 1; sequence <= 2; sequence++ {
		kind, payload := bridge.OutboundWire(bridge.KindEvent, bridge.SchemaConfigFileStatus,
			fmt.Sprintf("config-%d", sequence), map[string]any{"sequence": sequence})
		message, err := marshalPageEnvelope(kind, payload)
		if err != nil {
			t.Fatal(err)
		}
		if err := state.post(context.Background(), seam.ModuleBrowser, host, 1, kind, message, receipt); err != nil {
			t.Fatalf("config status before activation: %v", err)
		}
	}
	if len(receipts) != 1 || receipts[0] != "shell.cef.page.deferred" {
		t.Fatalf("deferral receipts = %v, want one shell.cef.page.deferred", receipts)
	}

	// Native CEF may begin accepting posts before the activation callback is
	// delivered to the host. That state still replaces the held snapshot.
	host.active = true
	kind, payload := bridge.OutboundWire(bridge.KindEvent, bridge.SchemaConfigFileStatus,
		"config-3", map[string]any{"sequence": 3})
	message, err := marshalPageEnvelope(kind, payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.post(context.Background(), seam.ModuleBrowser, host, 1, kind, message, receipt); err != nil {
		t.Fatalf("config status before activation callback: %v", err)
	}
	if err := state.flush(host, 1, receipt); err != nil {
		t.Fatalf("replay config status: %v", err)
	}
	if len(host.messages) != 1 {
		t.Fatalf("posted %d messages, want one latest state", len(host.messages))
	}
	var replay struct {
		Payload struct {
			SchemaVersion string `json:"schema_version"`
			Payload       struct {
				Sequence int `json:"sequence"`
			} `json:"payload"`
		} `json:"payload"`
	}
	if err := json.Unmarshal([]byte(host.messages[0]), &replay); err != nil {
		t.Fatal(err)
	}
	if replay.Payload.SchemaVersion != bridge.SchemaConfigFileStatus || replay.Payload.Payload.Sequence != 3 {
		t.Fatalf("replayed payload = %+v, want latest config status sequence 3", replay.Payload)
	}
	if len(receipts) != 2 || receipts[1] != "shell.cef.page.replayed" {
		t.Fatalf("receipts = %v, want one deferral and one replay", receipts)
	}
}
