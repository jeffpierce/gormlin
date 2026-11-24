package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

func gateLog() (*slog.Logger, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})), buf
}

func waitCause(t *testing.T, g *browserPaintGate) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cause, _, err := g.Wait(ctx)
	if err != nil {
		t.Fatalf("gate did not open: %v", err)
	}
	return cause
}

func (g *browserPaintGate) isOpen() bool {
	select {
	case <-g.open:
		return true
	default:
		return false
	}
}

func TestPaintGateRetainsFirstPaintBeforeArming(t *testing.T) {
	log, buf := gateLog()
	g := newBrowserPaintGate(log, time.Minute)
	g.Paint("conv", map[string]any{"surface": "desktop", "outcome": "ok"})
	g.Arm()
	if cause := waitCause(t, g); cause != browserReleasePaint {
		t.Fatalf("cause = %q, want paint", cause)
	}
	if !strings.Contains(buf.String(), "browser startup released") || !strings.Contains(buf.String(), "cause=paint") {
		t.Fatalf("release line missing the cause:\n%s", buf)
	}
}

func TestPaintGateOpensOnTimeoutAndLatePaintIsHarmless(t *testing.T) {
	log, buf := gateLog()
	g := newBrowserPaintGate(log, 20*time.Millisecond)
	g.Arm()
	if cause := waitCause(t, g); cause != browserReleaseTimeout {
		t.Fatalf("cause = %q, want timeout", cause)
	}
	g.Paint("conv", map[string]any{"surface": "desktop"}) // late: must not panic, close twice or change the cause
	g.NoUI("late")
	if cause := waitCause(t, g); cause != browserReleaseTimeout {
		t.Fatalf("a late paint changed the cause to %q", cause)
	}
	if !strings.Contains(buf.String(), "after the browser gate opened") {
		t.Fatalf("late paint was not logged:\n%s", buf)
	}
}

func TestPaintGateOpensWithNoUI(t *testing.T) {
	log, buf := gateLog()
	g := newBrowserPaintGate(log, time.Minute)
	g.Arm()
	g.NoUI("ready post failed")
	if cause := waitCause(t, g); cause != browserReleaseNoUI {
		t.Fatalf("cause = %q, want no_ui", cause)
	}
	if !strings.Contains(buf.String(), "ready post failed") {
		t.Fatalf("no_ui cause not logged:\n%s", buf)
	}
}

func TestPaintGateOpensOnceUnderConcurrentReleases(t *testing.T) {
	log, _ := gateLog()
	g := newBrowserPaintGate(log, 5*time.Millisecond)
	g.Arm()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); g.Paint("c", map[string]any{"surface": "desktop"}) }()
		go func() { defer wg.Done(); g.NoUI("x") }()
		go func() { defer wg.Done(); g.Arm() }()
	}
	wg.Wait()
	first := waitCause(t, g)
	if again := waitCause(t, g); again != first {
		t.Fatalf("cause changed from %q to %q", first, again)
	}
}

func TestPaintGateIgnoresThePhonesPaint(t *testing.T) {
	log, _ := gateLog()
	g := newBrowserPaintGate(log, time.Minute)
	g.Arm()
	g.Paint("conv", map[string]any{"surface": "browser_view"})
	if g.isOpen() {
		t.Fatal("a paint from the phone's page opened the desktop browser's gate")
	}
	g.Paint("conv", map[string]any{"surface": "desktop"})
	if !g.isOpen() {
		t.Fatal("the desktop's paint did not open the gate")
	}
}

func TestPaintGateWaitEndsWithTheContext(t *testing.T) {
	log, _ := gateLog()
	g := newBrowserPaintGate(log, time.Minute)
	g.Arm()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := g.Wait(ctx); err == nil {
		t.Fatal("Wait returned nil for a canceled context")
	}
	if g.isOpen() {
		t.Fatal("a canceled waiter opened the gate")
	}
}

func TestPaintGateUnarmedDoesNotOpenOnItsOwn(t *testing.T) {
	log, _ := gateLog()
	g := newBrowserPaintGate(log, 5*time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	if g.isOpen() {
		t.Fatal("the timeout ran before Publish armed it")
	}
}
