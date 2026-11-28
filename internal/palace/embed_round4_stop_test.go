package palace

// Re-review finding 2 on 14dc759 (embed round 4): a Stop that cancels a
// preparing Start while its configuration read is in flight comes back to Start
// as that cancellation, not as config_unavailable.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestStopDuringStartsConfigReadReachesStartAsCancellation(t *testing.T) {
	f := newDimsFixture(t, 3)
	f.seed(t, 0)
	reading := make(chan struct{}, 1)
	f.store.SetEmbeddingConfigReader(func(ctx context.Context) (EmbeddingConfig, error) {
		reading <- struct{}{}
		<-ctx.Done()
		return EmbeddingConfig{}, errors.New("authority read interrupted") // what an interrupted read returns
	})
	owner := NewIndexService(context.Background(), f.store)
	defer owner.Close()
	type outcome struct {
		run seam.PalaceIndexRun
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		run, err := owner.StartIndex(writerCtx(primeAgent), seam.PalaceIndexStart{CommandID: "start", Database: "main", Mode: "missing"})
		done <- outcome{run, err}
	}()
	select {
	case <-reading:
	case <-time.After(5 * time.Second):
		t.Fatal("Start never reached its configuration read")
	}
	stopped, err := owner.ControlIndex(writerCtx(primeAgent), seam.PalaceIndexControl{CommandID: "stop", Database: "main", Action: "stop"})
	if err != nil {
		t.Fatalf("stop = %+v, %v", stopped, err)
	}
	var got outcome
	select {
	case got = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after Stop")
	}
	cause, code := typedCause(got.err), seam.Code("")
	var typed seam.TypedError
	if errors.As(got.err, &typed) {
		code = typed.Code
	}
	if cause != "embedding_cancelled" || code != seam.CodeCancelled {
		t.Fatalf("Start after Stop = %v (cause %q, code %q); want embedding_cancelled / %s", got.err, cause, code, seam.CodeCancelled)
	}
	t.Logf("stop=%s start: code=%s cause=%s", stopped.State, code, cause)
}
