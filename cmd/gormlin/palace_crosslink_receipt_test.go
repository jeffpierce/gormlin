package main

// palace_crosslink_receipt_test.go — W-native; no quarry provenance. The receipt
// this asserts is the one docs/claude-code-palace-2d-result-2026-09-22.md quotes as
// the evidence that two surfaces were missing: "boot receipt shows
// graph_context_mounted=false, bridge_routes_mounted=false".
//
// Those two flags are what an operator reads instead of source, so they must be
// observations and never promises. The windowed path builds a bridge.Deps and the
// headless path builds none at all, so the same receipt has to say different, true
// things on the two paths — which is exactly what is checked here.

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type receiptCapture struct{ records []slog.Record }

func (c *receiptCapture) Enabled(context.Context, slog.Level) bool { return true }
func (c *receiptCapture) Handle(_ context.Context, record slog.Record) error {
	c.records = append(c.records, record)
	return nil
}
func (c *receiptCapture) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *receiptCapture) WithGroup(string) slog.Handler      { return c }

// attrs returns the one crosslink receipt's fields, failing if none was emitted.
func (c *receiptCapture) attrs(t *testing.T) map[string]any {
	t.Helper()
	for _, record := range c.records {
		if record.Message != "palace crosslink receipt" {
			continue
		}
		out := map[string]any{}
		record.Attrs(func(a slog.Attr) bool {
			out[a.Key] = a.Value.Any()
			return true
		})
		return out
	}
	t.Fatal("no palace crosslink receipt was emitted")
	return nil
}

type stubCrosslinkReader struct{}

func (stubCrosslinkReader) QueryCrosslinks(context.Context,
	seam.PalaceCrosslinkQuery) (seam.PalaceCrosslinkPage, error) {
	return seam.PalaceCrosslinkPage{}, nil
}
func (stubCrosslinkReader) FollowCrosslinks(context.Context,
	seam.PalaceCrosslinkFollow) (seam.PalaceCrosslinkFollowPage, error) {
	return seam.PalaceCrosslinkFollowPage{}, nil
}

type stubCrosslinkWriter struct{}

func (stubCrosslinkWriter) MutateCrosslink(context.Context,
	seam.PalaceCrosslinkMutation) (seam.PalaceCrosslinkReceipt, error) {
	return seam.PalaceCrosslinkReceipt{}, nil
}

type stubGraphContextService struct{}

func (stubGraphContextService) GraphContext(context.Context,
	seam.PalaceGraphContextQuery) (seam.PalaceGraphContextReply, error) {
	return seam.PalaceGraphContextReply{}, nil
}
func (stubGraphContextService) ExpandGraph(context.Context,
	seam.PalaceGraphExpandQuery) (seam.PalaceGraphExpandReply, error) {
	return seam.PalaceGraphExpandReply{}, nil
}

func wiredSurfaces() palaceSurfaces {
	return palaceSurfaces{crosslink: stubCrosslinkReader{}, crosslinkOut: stubCrosslinkWriter{},
		graphContext: stubGraphContextService{}, agentRegistryMounted: true, graphContextMounted: true}
}

// The windowed shape: a Deps carrying all three authorities flips
// bridge_routes_mounted, which is what the 2d witness could not observe.
func TestCrosslinkReceiptFlipsWhenTheBridgeCarriesTheRoutes(t *testing.T) {
	capture := &receiptCapture{}
	deps := bridge.Deps{PalaceCrosslink: stubCrosslinkReader{},
		PalaceCrosslinkMutation: stubCrosslinkWriter{}, PalaceGraphContext: stubGraphContextService{}}
	logPalaceCrosslinkReceipt(wiredSurfaces(), &deps, slog.New(capture))

	attrs := capture.attrs(t)
	for key, want := range map[string]bool{
		"query_wired": true, "mutation_wired": true, "graph_context_wired": true,
		"agent_registry_mounted": true, "graph_context_mounted": true,
		"bridge_routes_mounted": true, "bridge_present": true,
	} {
		if attrs[key] != want {
			t.Errorf("receipt %s = %v, want %v", key, attrs[key], want)
		}
	}
}

// The headless shape: no bridge at all. bridge_routes_mounted must read false and
// say so through bridge_present, while graph_context_mounted still reads true
// because the same service reaches palace_graph through the tool face's FamilyDeps.
func TestCrosslinkReceiptReportsAHeadlessRunWithoutABridgeHonestly(t *testing.T) {
	capture := &receiptCapture{}
	logPalaceCrosslinkReceipt(wiredSurfaces(), nil, slog.New(capture))

	attrs := capture.attrs(t)
	if attrs["bridge_routes_mounted"] != false || attrs["bridge_present"] != false {
		t.Errorf("headless receipt claimed a bridge: routes %v / present %v",
			attrs["bridge_routes_mounted"], attrs["bridge_present"])
	}
	if attrs["graph_context_mounted"] != true {
		t.Errorf("graph_context_mounted = %v, want true: the face carries the same service",
			attrs["graph_context_mounted"])
	}
}

// A partially wired bridge is not a wired one. If any of the three authorities is
// missing, some of the five verbs refuse, and a receipt that read true would be
// asserting a state the host does not have.
func TestCrosslinkReceiptRefusesToClaimAPartialBridge(t *testing.T) {
	for name, deps := range map[string]bridge.Deps{
		"no reader": {PalaceCrosslinkMutation: stubCrosslinkWriter{}, PalaceGraphContext: stubGraphContextService{}},
		"no writer": {PalaceCrosslink: stubCrosslinkReader{}, PalaceGraphContext: stubGraphContextService{}},
		"no graph":  {PalaceCrosslink: stubCrosslinkReader{}, PalaceCrosslinkMutation: stubCrosslinkWriter{}},
	} {
		capture := &receiptCapture{}
		partial := deps
		logPalaceCrosslinkReceipt(wiredSurfaces(), &partial, slog.New(capture))
		if attrs := capture.attrs(t); attrs["bridge_routes_mounted"] != false {
			t.Errorf("%s: bridge_routes_mounted = %v, want false", name, attrs["bridge_routes_mounted"])
		}
	}
}

// The unwired host: no Palace store at all is a real state, and every flag reads
// false rather than the constructor's intent.
func TestCrosslinkReceiptOnAHostWithNoPalace(t *testing.T) {
	capture := &receiptCapture{}
	logPalaceCrosslinkReceipt(palaceSurfaces{}, nil, slog.New(capture))
	attrs := capture.attrs(t)
	for _, key := range []string{"query_wired", "mutation_wired", "graph_context_wired",
		"agent_registry_mounted", "graph_context_mounted", "bridge_routes_mounted"} {
		if attrs[key] != false {
			t.Errorf("receipt %s = %v on a host with no Palace, want false", key, attrs[key])
		}
	}
}
