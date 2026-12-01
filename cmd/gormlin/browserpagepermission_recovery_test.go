package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

type pagePermissionRecoveryProbe struct {
	releases   []uint64
	reconciles int
	cancels    int
	releaseErr error
}

func (p *pagePermissionRecoveryProbe) PagePermissionEffectsRetired() bool { return false }
func (p *pagePermissionRecoveryProbe) CancelPagePermission(uint64, cef.PagePermissionProfile) (cef.PagePermissionAnswerObservation, error) {
	p.cancels++
	return cef.PagePermissionAnswerObservation{}, nil
}
func (p *pagePermissionRecoveryProbe) ReconcilePagePermissionEffect(uint64, cef.PagePermissionProfile, func() (cef.PagePermissionStamp, error)) (int, error) {
	p.reconciles++
	return 0, nil
}
func (p *pagePermissionRecoveryProbe) ReleasePagePermissionEffect(id uint64, _ cef.PagePermissionProfile) error {
	p.releases = append(p.releases, id)
	return p.releaseErr
}

func TestUnconfirmedPermissionAnswerIsReleasedThroughBrowserStateRoute(t *testing.T) {
	var logs bytes.Buffer
	b := newBrowserWiring(Gate{}, nil, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	req := cef.PagePermissionRequest{RequestID: 1, Origin: "https://example.test", Names: []string{"geolocation"}}
	if !b.admitPagePermissionOperation(req, cef.Handle(1)) {
		t.Fatal("permission admission refused")
	}
	b.pageAccess.operationMu.Lock()
	op := b.pageAccess.operations[1]
	op.ingressPending = false
	b.pageAccess.operationMu.Unlock()
	b.finishPagePermissionAnswer(op, cef.PagePermissionAnswerObservation{
		Callback: cef.PagePermissionCallbackConsumed, NativeReturned: true, NativeResult: 1,
	}, errors.New("setting readback unconfirmed"))

	before, err := b.BrowserControl(context.Background(), bridge.BrowserControlEvent{Action: bridge.BrowserActionState})
	if err != nil || len(before.PagePermissions) != 1 {
		t.Fatalf("state route before recovery returned %+v, err=%v", before.PagePermissions, err)
	}
	if before.PagePermissions[0].RecoveryDetail != "Answer sent." {
		t.Fatalf("state route misreported the unconfirmed readback: %+v", before.PagePermissions[0])
	}
	if !op.releaseWanted {
		t.Fatal("unknown callback outcome did not request cleanup")
	}
	b.mu.Lock()
	b.attached = true
	b.mu.Unlock()
	answer, err := b.BrowserControl(context.Background(), bridge.BrowserControlEvent{
		Action: bridge.BrowserActionPagePermissionAllowOnce, RequestID: "1", RequestRevision: before.PagePermissions[0].ContentRevision,
	})
	if err != nil || answer.Outcome != "rejected" || answer.ErrorCode != "page_permission_changed" {
		t.Fatalf("browser control handler did not reject a replayed answer: %+v, err=%v", answer, err)
	}

	host := &pagePermissionRecoveryProbe{}
	if !b.reconcilePagePermissionOperations(host) {
		t.Fatal("recovery did not complete cleanup")
	}
	if !reflect.DeepEqual(host.releases, []uint64{1}) || host.reconciles != 0 || host.cancels != 0 {
		t.Fatalf("recovery replayed or failed to release the effect: %+v", host)
	}
	after, err := b.BrowserControl(context.Background(), bridge.BrowserControlEvent{Action: bridge.BrowserActionState})
	if err != nil || len(after.PagePermissions) != 0 {
		t.Fatalf("state route retained the released row: %+v, err=%v", after.PagePermissions, err)
	}
	if !strings.Contains(logs.String(), "browser page permission recovery released") ||
		!strings.Contains(logs.String(), "cause=answer_sent_readback_unconfirmed") ||
		!strings.Contains(logs.String(), "original_callback_replayed=false") {
		t.Fatalf("cleanup receipt did not identify the cause and no-replay result: %s", logs.String())
	}
}

func TestPermissionEffectReleaseWarnsOnceAfterThreeFailures(t *testing.T) {
	var logs bytes.Buffer
	b := newBrowserWiring(Gate{}, nil, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	req := cef.PagePermissionRequest{RequestID: 7, Origin: "https://example.test", Names: []string{"geolocation"}}
	if !b.admitPagePermissionOperation(req, cef.Handle(1)) {
		t.Fatal("permission admission refused")
	}
	b.pageAccess.operationMu.Lock()
	op := b.pageAccess.operations[7]
	op.ingressPending = false
	b.pageAccess.operationMu.Unlock()
	b.finishPagePermissionAnswer(op, cef.PagePermissionAnswerObservation{Callback: cef.PagePermissionCallbackUnknown}, nil)

	host := &pagePermissionRecoveryProbe{releaseErr: errors.New("native effect still retained")}
	for failure := uint32(1); failure <= 3; failure++ {
		if b.reconcilePagePermissionOperations(host) {
			t.Fatalf("release failure %d reported cleanup complete", failure)
		}
		warns := strings.Count(logs.String(), "msg=\"browser page permission effect release failed\"")
		want := 0
		if failure == 3 {
			want = 1
		}
		if warns != want {
			t.Fatalf("after %d failures, warning count=%d want=%d; logs=%s", failure, warns, want, logs.String())
		}
	}
	if !strings.Contains(logs.String(), "cause=page_permission_effect_release_failed") ||
		!strings.Contains(logs.String(), "consecutive_failures=3") ||
		!strings.Contains(logs.String(), "error=\"native effect still retained\"") {
		t.Fatalf("third-failure warning lost its cause: %s", logs.String())
	}

	host.releaseErr = nil
	if !b.reconcilePagePermissionOperations(host) {
		t.Fatal("successful release did not complete cleanup")
	}
	if !strings.Contains(logs.String(), "prior_release_failures=3") ||
		!strings.Contains(logs.String(), "original_callback_replayed=false") {
		t.Fatalf("successful release receipt did not report recovery: %s", logs.String())
	}
	if got := strings.Count(logs.String(), "msg=\"browser page permission recovery released\""); got != 1 {
		t.Fatalf("success receipt count=%d want=1; logs=%s", got, logs.String())
	}
}

func TestUnknownPermissionRowsDoNotExhaustAdmissionCapacity(t *testing.T) {
	b := newBrowserWiring(Gate{}, nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	host := &pagePermissionRecoveryProbe{}
	for id := uint64(1); id <= 200; id++ {
		req := cef.PagePermissionRequest{RequestID: id, Origin: "https://example.test", Names: []string{"geolocation"}}
		if !b.admitPagePermissionOperation(req, cef.Handle(1)) {
			t.Fatalf("admission refused at request %d", id)
		}
		b.pageAccess.operationMu.Lock()
		op := b.pageAccess.operations[id]
		op.ingressPending = false
		b.pageAccess.operationMu.Unlock()
		b.finishPagePermissionAnswer(op, cef.PagePermissionAnswerObservation{
			Callback: cef.PagePermissionCallbackUnknown,
		}, errors.New("setting readback unconfirmed"))
		if !b.reconcilePagePermissionOperations(host) {
			t.Fatalf("recovery did not release request %d", id)
		}
	}
	if !b.admitPagePermissionOperation(cef.PagePermissionRequest{RequestID: 201, Origin: "https://example.test", Names: []string{"geolocation"}}, cef.Handle(1)) {
		t.Fatal("unknown rows exhausted permission admission capacity")
	}
	if len(host.releases) != 200 || host.reconciles != 0 || host.cancels != 0 {
		t.Fatalf("unexpected cleanup calls after 200 unknown outcomes: %+v", host)
	}
}
