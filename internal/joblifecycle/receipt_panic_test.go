package joblifecycle

import (
	"context"
	"log/slog"
	"testing"
)

type lifecyclePanicHandler struct{}

func (lifecyclePanicHandler) Enabled(context.Context, slog.Level) bool { return true }
func (lifecyclePanicHandler) Handle(context.Context, slog.Record) error {
	panic("lifecycle receipt panic")
}
func (h lifecyclePanicHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h lifecyclePanicHandler) WithGroup(string) slog.Handler      { return h }

func TestPlacementNotificationSurvivesReceiptPanic(t *testing.T) {
	svc, files, owner := placementFixture(t)
	svc.log = slog.New(lifecyclePanicHandler{})
	var recovered any
	func() { defer func() { recovered = recover() }(); _ = svc.Archive("child", "fixture") }()
	if recovered != "lifecycle receipt panic" {
		t.Fatalf("lost receipt panic: %v", recovered)
	}
	select {
	case err := <-owner.notify:
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("durable placement owner notification was lost")
	}
	if _, archived, err := files.ReadRetained("child"); err != nil || !archived {
		t.Fatalf("archived=%v err=%v", archived, err)
	}
}
