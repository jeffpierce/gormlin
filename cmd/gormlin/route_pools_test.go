package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type routePoolTestPage struct {
	inbound func(string, json.RawMessage)
	replies chan json.RawMessage
}

func (p *routePoolTestPage) OnPageMessage(handler func(string, json.RawMessage)) {
	p.inbound = handler
}

func (p *routePoolTestPage) PostToPage(_ seam.ModuleName, kind string, payload any) error {
	if kind != string(bridge.KindReply) {
		return nil
	}
	raw, err := json.Marshal(payload)
	if err == nil {
		p.replies <- raw
	}
	return err
}

type routePoolTestLogBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func TestRoutePoolListRetriesConfigurationReadToSuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var output routePoolTestLogBuffer
	log := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.DataRoot = t.TempDir()
	cfg.MemoryDatabaseDirectory = filepath.Join(cfg.DataRoot, "memory")
	authority, err := config.OpenAuthorityWithOptions(ctx, h, cfg, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(authority.Close)
	store := routing.NewStore(h.Settings, log)
	pools := routing.NewPools(store, nil, nil)
	pools.SetVendorOrderReader(func(ctx context.Context) (routing.VendorOrder, error) {
		snapshot, err := readRoutingSnapshot(ctx, authority, log)
		if err != nil {
			return routing.VendorOrder{}, err
		}
		saved, err := readRoutingVendorOrder(ctx, store, log)
		if err != nil {
			return routing.VendorOrder{}, err
		}
		return routing.EffectiveVendorOrder(saved, snapshotDirectVendors(snapshot)), nil
	})
	var reads atomic.Int32
	stopFailure := authority.SubscribeConsumer("test-transient-route-read", func(config.Snapshot) error {
		if reads.Add(1) == 1 {
			return seam.TypedError{Code: seam.CodeConfigInvalid, Message: "temporary read failure",
				UnderlyingCause: seam.UnderlyingCause{Source: "test", Type: "synthetic_transient_route_read", Message: "retry succeeds"}}
		}
		return nil
	})
	t.Cleanup(stopFailure)
	page := &routePoolTestPage{replies: make(chan json.RawMessage, 2)}
	bridge.Attach(page, bridge.Deps{RoutePools: pools, Lanes: bridge.NewLanes(log), Log: log})
	_, request := bridge.OutboundWire(bridge.KindQuery, routing.SchemaPools, "c11-retry-success", routing.PoolsRequest{Action: routing.PoolsList})
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	page.inbound(string(bridge.KindQuery), raw)
	select {
	case wire := <-page.replies:
		reply, err := bridge.Decode(string(bridge.KindReply), wire)
		if err != nil {
			t.Fatal(err)
		}
		var result routing.PoolsReply
		if err := json.Unmarshal(reply.Payload, &result); err != nil {
			t.Fatal(err)
		}
		if result.VendorOrder == nil {
			t.Fatalf("route-pool handler did not return its refreshed vendor order: %s", reply.Payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("route-pool handler did not reply after configuration recovery")
	}
	if reads.Load() != 2 {
		t.Fatalf("configuration consumer ran %d times, want initial read plus successful retry", reads.Load())
	}
	if logs := output.String(); !strings.Contains(logs, "routing: configuration read retry") ||
		!strings.Contains(logs, "synthetic_transient_route_read") || !strings.Contains(logs, "outcome=recovered") {
		t.Fatalf("route retry did not record its recovered cause: %s", logs)
	}
}

func (b *routePoolTestLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *routePoolTestLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func TestAutoRouteConfigReadFailureHidesCauseButKeepsLog(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var output routePoolTestLogBuffer
	log := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.DataRoot = t.TempDir()
	cfg.MemoryDatabaseDirectory = filepath.Join(cfg.DataRoot, "memory")
	authority, err := config.OpenAuthorityWithOptions(ctx, h, cfg, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(authority.Close)
	readCause := seam.TypedError{Code: seam.CodeConfigInvalid, Message: "The local configuration read failed.",
		UnderlyingCause: seam.UnderlyingCause{Source: "test", Type: "synthetic_auto_config_read", Message: "temporary local read failure"}}
	stopFailure := authority.SubscribeConsumer("test-auto-route-read", func(config.Snapshot) error { return readCause })
	t.Cleanup(stopFailure)
	if _, err := authority.Read(ctx); err == nil {
		t.Fatal("fixture config consumer unexpectedly succeeded")
	}
	w := &windowStartup{ctx: ctx, log: log}
	pools := composeRoutingPools(windowDeps{homes: h, configAuthority: authority}, w)
	page := &routePoolTestPage{replies: make(chan json.RawMessage, 2)}
	lanes := bridge.NewLanes(log)
	bridge.Attach(page, bridge.Deps{RoutePools: pools, Lanes: lanes, Log: log})

	choice := seam.RouteModelIntent{PoolID: seam.AutoPoolID, AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: "type", RouteGeneration: 1, CredentialReference: "credential", CredentialGeneration: 1,
		BillingLaneID: "payer", ExecutionMode: seam.ExecutionModeOrdinary}
	_, request := bridge.OutboundWire(bridge.KindQuery, routing.SchemaPools, "c11-auto", routing.PoolsRequest{
		Action: routing.PoolsAuto, RouteModel: &choice,
	})
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	page.inbound(string(bridge.KindQuery), raw)
	var wire json.RawMessage
	select {
	case wire = <-page.replies:
	case <-time.After(2 * time.Second):
		t.Fatal("Auto route did not reply")
	}
	reply, err := bridge.Decode(string(bridge.KindReply), wire)
	if err != nil {
		t.Fatal(err)
	}
	var got routing.PoolsReply
	if err := json.Unmarshal(reply.Payload, &got); err != nil {
		t.Fatal(err)
	}
	if got.Auto == nil {
		t.Fatalf("Auto route omitted its view: %s", reply.Payload)
	}
	if got.Auto.Unavailable != "Auto is unavailable right now." {
		t.Fatalf("Auto route exposed config-read detail %q", got.Auto.Unavailable)
	}
	if got.Auto.Cause != routing.AutoCauseRouteUnavailable {
		t.Fatalf("Auto route cause = %q, want generic route-unavailable", got.Auto.Cause)
	}
	logs := output.String()
	if !strings.Contains(logs, "routing: configuration read retry") || !strings.Contains(logs, "synthetic_auto_config_read") {
		t.Fatalf("retry log lost the cause: %s", logs)
	}
	if !strings.Contains(logs, "routing: configuration unreadable") {
		t.Fatalf("persistent refusal lost its existing WARN: %s", logs)
	}
}

func TestAutoRouteVendorPreferenceFailureHidesCauseButKeepsLog(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var output routePoolTestLogBuffer
	log := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.DataRoot = t.TempDir()
	cfg.MemoryDatabaseDirectory = filepath.Join(cfg.DataRoot, "memory")
	authority, err := config.OpenAuthorityWithOptions(ctx, h, cfg, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(authority.Close)
	if err := h.Settings.Write("route_pools", map[string]any{"vendor_order": "malformed"}); err != nil {
		t.Fatal(err)
	}
	w := &windowStartup{ctx: ctx, log: log}
	pools := composeRoutingPools(windowDeps{homes: h, configAuthority: authority}, w)
	page := &routePoolTestPage{replies: make(chan json.RawMessage, 2)}
	lanes := bridge.NewLanes(log)
	bridge.Attach(page, bridge.Deps{RoutePools: pools, Lanes: lanes, Log: log})

	choice := seam.RouteModelIntent{PoolID: seam.AutoPoolID, AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: "type", RouteGeneration: 1, CredentialReference: "credential", CredentialGeneration: 1,
		BillingLaneID: "payer", ExecutionMode: seam.ExecutionModeOrdinary}
	_, request := bridge.OutboundWire(bridge.KindQuery, routing.SchemaPools, "c11-vendor", routing.PoolsRequest{
		Action: routing.PoolsAuto, RouteModel: &choice,
	})
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	page.inbound(string(bridge.KindQuery), raw)
	var wire json.RawMessage
	select {
	case wire = <-page.replies:
	case <-time.After(2 * time.Second):
		t.Fatal("Auto route did not reply")
	}
	reply, err := bridge.Decode(string(bridge.KindReply), wire)
	if err != nil {
		t.Fatal(err)
	}
	var got routing.PoolsReply
	if err := json.Unmarshal(reply.Payload, &got); err != nil {
		t.Fatal(err)
	}
	if got.Auto == nil {
		t.Fatalf("Auto route omitted its view: %s", reply.Payload)
	}
	if got.Auto.Unavailable != "Auto is unavailable right now." {
		t.Fatalf("Auto route exposed saved-vendor detail %q", got.Auto.Unavailable)
	}
	if got.Auto.Cause != "auto_vendor_preference_unavailable" {
		t.Fatalf("Auto route cause = %q, want generic vendor-preference-unavailable", got.Auto.Cause)
	}
	logs := output.String()
	if !strings.Contains(logs, "routing: vendor preference read retry") || !strings.Contains(logs, "cannot unmarshal string into Go struct field legacyDocument.vendor_order") {
		t.Fatalf("retry log lost the saved-preference read cause: %s", logs)
	}
	if !strings.Contains(logs, "routing: vendor preference unreadable") {
		t.Fatalf("persistent refusal lost its existing WARN: %s", logs)
	}
}
