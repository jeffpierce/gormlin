package jobs

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type replayOnJobNotice struct {
	store   *Store
	command seam.JobCancelCommand
	once    atomic.Bool
	result  chan error
}

func (sink *replayOnJobNotice) Changed(_ seam.StateTopic, _ string, _ int64) {
	if !sink.once.CompareAndSwap(false, true) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	replay, err := sink.store.AdmitCancel(ctx, sink.command)
	if err == nil && !replay.Replayed {
		err = jobErr(seam.CodeJobConflict, "notification reentry did not replay the original action")
	}
	sink.result <- err
}

func TestActionNotificationCanReplaySameCommand(t *testing.T) {
	h, store, job := actionFixture(t)
	command := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "reentry", ExpectedRevision: 1}
	sink := &replayOnJobNotice{store: store, command: command, result: make(chan error, 1)}
	h.Jobs.SetStateChangeSink(sink)
	if _, err := store.AdmitCancel(context.Background(), command); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-sink.result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("same-command replay did not complete during notification")
	}
}
