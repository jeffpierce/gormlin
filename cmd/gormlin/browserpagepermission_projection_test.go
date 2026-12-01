package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

func TestBrowserStateRouteHidesPermissionRecoveryCeremony(t *testing.T) {
	var logs bytes.Buffer
	b := newBrowserWiring(Gate{}, nil, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	op := &pagePermissionOperation{
		base: pendingPagePrompt{
			requestID: 7,
			prompt: bridge.BrowserPagePermission{
				ID: "7", Origin: "https://example.test", Permissions: []string{"geolocation"}, ContentRevision: 1,
			},
		},
		callback: cef.PagePermissionCallbackHeld,
		visible:  true,
	}
	b.pageAccess.operations = map[uint64]*pagePermissionOperation{7: op}
	b.finishPagePermissionAnswer(op, cef.PagePermissionAnswerObservation{Callback: cef.PagePermissionCallbackUnknown}, nil)

	result, err := b.BrowserControl(context.Background(), bridge.BrowserControlEvent{Action: bridge.BrowserActionState})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.PagePermissions) != 1 {
		t.Fatalf("browser state route returned %d recovery rows, want one", len(result.PagePermissions))
	}
	row := result.PagePermissions[0]
	if row.CallbackState != string(cef.PagePermissionCallbackUnknown) {
		t.Fatalf("browser state route lost callback state: %+v", row)
	}
	if row.RecoveryState != "" || row.RecoveryDetail != "Answer not confirmed. Ask again if you still want it." {
		t.Fatalf("browser state route exposed recovery state or lost its plain outcome: %+v", row)
	}
	if !strings.Contains(logs.String(), "recovery_state=unknown") {
		t.Fatalf("permission recovery cause missing from callback log: %s", logs.String())
	}
}

func TestBrowserStateRouteProjectsOnlyHonestPermissionOutcomes(t *testing.T) {
	tests := []struct {
		name        string
		observation cef.PagePermissionAnswerObservation
		wantDetail  string
	}{
		{name: "confirmed success", observation: cef.PagePermissionAnswerObservation{Callback: cef.PagePermissionCallbackConsumed, NativeReturned: true, NativeResult: 1, ShadowConfirmed: true}, wantDetail: "Answer sent."},
		{name: "unconfirmed success", observation: cef.PagePermissionAnswerObservation{Callback: cef.PagePermissionCallbackConsumed, NativeReturned: true, NativeResult: 1}, wantDetail: "Answer sent."},
		{name: "completed native answer", observation: cef.PagePermissionAnswerObservation{Callback: cef.PagePermissionCallbackConsumed, NativeReturned: true, NativeResult: -5}, wantDetail: "Answer sent."},
		{name: "unknown delivery", observation: cef.PagePermissionAnswerObservation{Callback: cef.PagePermissionCallbackUnknown}, wantDetail: "Answer not confirmed. Ask again if you still want it."},
		{name: "denied", observation: cef.PagePermissionAnswerObservation{Callback: cef.PagePermissionCallbackConsumed, NativeReturned: true, NativeResult: -2}, wantDetail: ""},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBrowserWiring(Gate{}, nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, &slog.HandlerOptions{Level: slog.LevelDebug})))
			op := &pagePermissionOperation{
				base:     pendingPagePrompt{requestID: uint64(i + 1), prompt: bridge.BrowserPagePermission{ID: "7", Origin: "https://example.test", ContentRevision: 1}},
				callback: cef.PagePermissionCallbackHeld, visible: true,
			}
			b.pageAccess.operations = map[uint64]*pagePermissionOperation{op.base.requestID: op}
			b.finishPagePermissionAnswer(op, tt.observation, nil)
			result, err := b.BrowserControl(context.Background(), bridge.BrowserControlEvent{Action: bridge.BrowserActionState})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.PagePermissions) != 1 {
				t.Fatalf("browser state route returned %d permission rows, want one", len(result.PagePermissions))
			}
			if got := result.PagePermissions[0].RecoveryDetail; got != tt.wantDetail {
				t.Fatalf("browser state route recovery detail = %q, want %q", got, tt.wantDetail)
			}
			if result.PagePermissions[0].RecoveryState != "" {
				t.Fatalf("browser state route exposed recovery state %q", result.PagePermissions[0].RecoveryState)
			}
		})
	}
}
