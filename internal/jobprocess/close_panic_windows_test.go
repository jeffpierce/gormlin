//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

type closePanicHandler struct{ calls atomic.Int32 }

type observerPanicHandler struct{}

type terminateReentryHandler struct {
	process *process
	entered atomic.Bool
	result  chan error
}

func (*terminateReentryHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *terminateReentryHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "job group termination requested" && h.entered.CompareAndSwap(false, true) {
		h.result <- h.process.Terminate(context.Background())
	}
	return nil
}
func (h *terminateReentryHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *terminateReentryHandler) WithGroup(string) slog.Handler      { return h }

func (observerPanicHandler) Enabled(context.Context, slog.Level) bool { return true }
func (observerPanicHandler) Handle(context.Context, slog.Record) error {
	panic("injected observer logger panic")
}
func (h observerPanicHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h observerPanicHandler) WithGroup(string) slog.Handler      { return h }

func (*closePanicHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *closePanicHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "job group termination requested" && h.calls.Add(1) == 1 {
		panic("injected logger panic")
	}
	return nil
}

func TestCloseReportsReaderFailureSeparatelyFromExit(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	p := &process{pipes: &processPipes{out: reader}, done: make(chan struct{}), readersDone: make(chan struct{}), result: seam.JobProcessExit{RootExited: true, GroupEmpty: true}}
	close(p.done)
	close(p.readersDone)
	if err := p.Close(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("reader close failure lost: %v", err)
	}
	exit, err := p.Wait(context.Background())
	if err != nil || !exit.RootExited || !exit.GroupEmpty {
		t.Fatalf("separate exit facts changed: %+v, %v", exit, err)
	}
	if err := p.Close(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("reader close failure lost on retry: %v", err)
	}
}

func TestCloseReaderFailureDoesNotWaitForCallbacks(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	p := &process{pipes: &processPipes{out: reader}, readersDone: make(chan struct{})}
	result := make(chan error, 1)
	go func() { result <- p.Close() }()
	select {
	case err := <-result:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("reader failure lost: %v", err)
		}
	case <-time.After(2 * time.Second):
		close(p.readersDone)
		<-result
		t.Fatal("Close waited for callbacks after reader close failed")
	}
}

func TestObserveCleanupHonorsContextWhileCloseBusy(t *testing.T) {
	p := &process{}
	p.closeMu.Lock()
	defer p.closeMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := p.ObserveCleanup(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("busy cleanup observation: %v", err)
	}
}
func (h *closePanicHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *closePanicHandler) WithGroup(string) slog.Handler      { return h }

func TestCloseDoesNotRepeatUnconfirmedTermination(t *testing.T) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := &closePanicHandler{}
	p := &process{job: job, assigned: true, pipes: &processPipes{}, log: slog.New(handler), done: make(chan struct{}), readersDone: make(chan struct{})}
	t.Cleanup(func() {
		if p.job != 0 {
			_ = windows.CloseHandle(p.job)
		}
	})
	close(p.done)
	close(p.readersDone)
	if err := p.Close(); err == nil {
		t.Error("unconfirmed group cleanup reported success")
	}
	if err := p.Close(); err == nil {
		t.Error("subsequent Close falsely reported success")
	}
	if handler.calls.Load() != 1 {
		t.Fatalf("termination requested %d times", handler.calls.Load())
	}
	if p.job == 0 {
		t.Fatal("unconfirmed group handle was released")
	}
}

func TestCompletedCloseSurvivesDiagnosticPanic(t *testing.T) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := &closePanicHandler{}
	p := &process{job: job, assigned: true, pipes: &processPipes{}, log: slog.New(handler), done: make(chan struct{}), readersDone: make(chan struct{})}
	close(p.readersDone)
	finished := make(chan error, 1)
	go func() { finished <- p.Close() }()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for {
		p.mu.Lock()
		requested := p.terminateKnown
		p.mu.Unlock()
		if requested {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("termination request was not recorded")
		case <-time.After(time.Millisecond):
		}
	}
	p.result = seam.JobProcessExit{RootExited: true, GroupEmpty: true}
	close(p.done)
	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("completed close lost: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("completed close did not return")
	}
	if handler.calls.Load() != 1 || p.job != 0 {
		t.Fatal("termination or handle completion was not retained")
	}
	if err := p.Close(); err != nil {
		t.Fatalf("completed close replay lost: %v", err)
	}
}

func TestDirectTerminationPanicDoesNotRepeatRequest(t *testing.T) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := &closePanicHandler{}
	p := &process{job: job, assigned: true, pipes: &processPipes{}, log: slog.New(handler), done: make(chan struct{}), readersDone: make(chan struct{}), result: seam.JobProcessExit{RootExited: true, GroupEmpty: true}}
	close(p.done)
	close(p.readersDone)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("expected logger panic")
			}
		}()
		_ = p.Terminate(context.Background())
	}()
	if err := p.Terminate(context.Background()); err != nil {
		t.Fatalf("known request result lost: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("observed cleanup: %v", err)
	}
	if handler.calls.Load() != 1 {
		t.Fatalf("termination requested %d times", handler.calls.Load())
	}
	if p.job != 0 {
		_ = windows.CloseHandle(p.job)
		t.Fatal("observed-empty job handle not released")
	}
}

func TestUnconfirmedNativeRequestRemainsTypedAndIsNotRepeated(t *testing.T) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	handler := &closePanicHandler{}
	p := &process{job: job, assigned: true, log: slog.New(handler), terminateAttempted: true,
		terminateErr: failure("terminate_unconfirmed", seam.ErrJobProcessTerminateUnconfirmed)}
	if err := p.Terminate(context.Background()); !errors.Is(err, seam.ErrJobProcessTerminateUnconfirmed) {
		t.Fatalf("unconfirmed request was lost: %v", err)
	}
	if handler.calls.Load() != 0 {
		t.Fatal("unconfirmed native request was repeated")
	}
}

func TestObserverLoggerPanicCannotSuppressPublication(t *testing.T) {
	p := &process{log: slog.New(observerPanicHandler{}), done: make(chan struct{})}
	p.observe()
	if _, err := p.Wait(context.Background()); err == nil {
		t.Fatal("failed observation reported success")
	}
}

func TestTerminationLoggerCanReenterSameOwner(t *testing.T) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := &terminateReentryHandler{result: make(chan error, 1)}
	p := &process{job: job, assigned: true, done: make(chan struct{}), readersDone: make(chan struct{}), pipes: &processPipes{}, result: seam.JobProcessExit{RootExited: true, GroupEmpty: true}}
	handler.process, p.log = p, slog.New(handler)
	finished := make(chan error, 1)
	go func() { finished <- p.Terminate(context.Background()) }()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		_ = windows.CloseHandle(job)
		t.Fatal("termination logger blocked reentering the owner")
	}
	if err := <-handler.result; err != nil {
		t.Fatalf("reentered request: %v", err)
	}
	close(p.done)
	close(p.readersDone)
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}
