package bridge

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRetireCancellationSeesTerminalShutdown(t *testing.T) {
	lanes := NewLanes(nil)
	defer func() { _ = lanes.Close(context.Background()) }()

	started := make(chan struct{})
	jobCancelled := make(chan struct{})
	observed := make(chan bool, 1)
	originalCancel := lanes.jobCancel
	lanes.jobCancel = func() {
		originalCancel()
		<-jobCancelled
	}
	accepted, rejection := lanes.dispatch(seam.LaneCommand, "", "retire-test", func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		close(jobCancelled)
		observed <- lanes.HostShutdownStarted()
	}, false, nil)
	if !accepted {
		t.Fatalf("dispatch rejected: %#v", rejection)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("job did not start")
	}

	lanes.Retire()
	select {
	case got := <-observed:
		if !got {
			t.Fatal("job observed cancellation before terminal shutdown was published")
		}
	case <-time.After(time.Second):
		t.Fatal("job did not observe Retire cancellation")
	}
}

func TestReversibleCloseCancellationIsNotTerminalShutdown(t *testing.T) {
	lanes := NewLanes(nil)
	defer func() { _ = lanes.Close(context.Background()) }()
	started := make(chan struct{})
	observed := make(chan bool, 1)
	accepted, rejection := lanes.dispatch(seam.LaneCommand, "", "close-attempt-test", func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		observed <- lanes.HostShutdownStarted()
	}, false, nil)
	if !accepted {
		t.Fatalf("dispatch rejected: %#v", rejection)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("job did not start")
	}

	lanes.BeginReversibleClose()
	select {
	case got := <-observed:
		if got {
			t.Fatal("reversible close was reported as terminal shutdown")
		}
	case <-time.After(time.Second):
		t.Fatal("job did not observe reversible-close cancellation")
	}
	lanes.ResumeAfterDeclinedClose()
}
