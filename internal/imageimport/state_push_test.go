package imageimport

import (
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type importSink struct {
	moved atomic.Int32
	scope atomic.Value
}

// Changed stores the scope BEFORE counting the push: a test that waits for
// moved and then reads scope must never see the count without its scope
// (expiry_timer_test.go read <nil> on Windows CI, gormlin_bugs:634).
func (i *importSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	if topic == seam.StateTopicImageImport {
		i.scope.Store(scope)
		i.moved.Add(1)
	}
}

// An upload leaving processing is one event scoped to its id, which replaces the page's 250 ms status loop.
func TestFinishedImportIsPushedWithItsUploadID(t *testing.T) {
	s := &Service{}
	s.finished("no sink yet")
	sink := &importSink{}
	s.SetStateChangeSink(sink)
	s.finished("upload-9")
	if sink.moved.Load() != 1 || sink.scope.Load() != "upload-9" {
		t.Fatalf("moved=%d scope=%v, want one push scoped to upload-9", sink.moved.Load(), sink.scope.Load())
	}
}
