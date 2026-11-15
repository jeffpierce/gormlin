//go:build unix

package jobprocess

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type closePanicHandler struct{}

func (closePanicHandler) Enabled(context.Context, slog.Level) bool  { return true }
func (closePanicHandler) Handle(context.Context, slog.Record) error { panic("injected logger panic") }
func (h closePanicHandler) WithAttrs([]slog.Attr) slog.Handler      { return h }
func (h closePanicHandler) WithGroup(string) slog.Handler           { return h }

func TestClosePanicDoesNotBecomeSuccessfulReplay(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	p := &unixProcess{log: slog.New(closePanicHandler{}), pipes: &processPipes{out: reader}, done: make(chan struct{}), readersDone: make(chan struct{}), result: seam.JobProcessExit{RootExited: true, GroupEmpty: true}}
	close(p.done)
	close(p.readersDone)
	if err := p.Close(); err == nil {
		t.Fatal("reader failure was hidden by a diagnostic panic")
	}
	if err := p.Close(); err == nil {
		t.Fatal("subsequent Close falsely reported success")
	}
}

func TestCompletedCloseSurvivesDiagnosticPanic(t *testing.T) {
	p := &unixProcess{log: slog.New(closePanicHandler{}), pipes: &processPipes{}, done: make(chan struct{}), readersDone: make(chan struct{}), result: seam.JobProcessExit{RootExited: true, GroupEmpty: true}}
	close(p.done)
	close(p.readersDone)
	if err := p.Close(); err != nil {
		t.Fatalf("completed close lost: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("completed close replay lost: %v", err)
	}
}

func TestObserverPanicPublishesIncompleteEvidence(t *testing.T) {
	p := &unixProcess{log: slog.New(closePanicHandler{}), done: make(chan struct{})}
	p.observe()
	if _, err := p.Wait(context.Background()); err == nil {
		t.Fatal("interrupted observer reported success")
	}
}
