//go:build windows || darwin || linux

package shell

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCEFDeferredTruthPreservesActualWireCorrelation(t *testing.T) {
	host := &pageStateHostStub{closing: make(chan struct{}), closed: make(chan struct{})}
	state := new(cefPageState)
	observed := map[string]string{}
	receipt := func(name string, fields ...any) {
		for i := 0; i+1 < len(fields); i += 2 {
			if fields[i] == "op_id" {
				observed[name] = fields[i+1].(string)
			}
		}
	}
	kind, payload := bridge.OutboundWire(bridge.KindEvent, bridge.SchemaConfigFileStatus, "actual-wire-correlation", map[string]any{"sequence": 1})
	wire, err := marshalPageEnvelope(kind, payload)
	if err != nil {
		t.Fatal(err)
	}
	if err = state.post(context.Background(), seam.ModuleBrowser, host, 1, kind, wire, receipt); err != nil {
		t.Fatal(err)
	}
	if err = state.flush(host, 1, receipt); err != nil {
		t.Fatal(err)
	}
	host.active = true
	if err = state.flush(host, 1, receipt); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shell.cef.page.deferred", "shell.cef.page.replay_deferred", "shell.cef.page.replayed"} {
		if observed[name] != "actual-wire-correlation" {
			t.Fatalf("%s correlation=%q", name, observed[name])
		}
	}
	if len(host.messages) != 1 || host.messages[0] != wire {
		t.Fatal("replayed state differs from actual outbound wire")
	}
	t.Log("actual OutboundWire/marshalPageEnvelope correlation retained across deferral, retry deferral, and replay")
}
