package palace

// Senior re-review finding 4 on 9f8abb4 (embed round 7): the configured
// embedding timeout holds through decoding and validation, so a vector that
// is finished only after it is not returned or committed.

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestTimeoutDuringValidationReturnsNoVector(t *testing.T) {
	f := newDimsFixture(t, 3)
	ids := f.seed(t, 0)
	f.cfg.TimeoutSeconds = 1
	f.store.ConfigureEmbedding(f.cfg)
	embeddingResponseChecked = func(ctx context.Context) { <-ctx.Done() } // the deadline passes after the last request check
	t.Cleanup(func() { embeddingResponseChecked = func(context.Context) {} })
	started := time.Now()
	_, err := f.store.embedMemory(writerCtx(primeAgent), seam.PalaceEmbedRequest{CommandID: "late", Database: "main", MemoryID: ids[0]}, "")
	elapsed := time.Since(started)
	if cause := typedCause(err); cause != "embedding_timeout" || f.vectorLen(t, ids[0]) != 0 || elapsed < time.Second {
		t.Fatalf("err %v (cause %q) after %v, vector %d; want a timeout at the 1s setting and no vector", err, cause, elapsed.Round(time.Millisecond), f.vectorLen(t, ids[0]))
	}
	t.Logf("deadline during validation: cause=embedding_timeout after %v, vector not saved", elapsed.Round(time.Millisecond))
}
