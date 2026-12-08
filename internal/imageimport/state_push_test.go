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

func (i *importSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	if topic == seam.StateTopicImageImport {
		i.scope.Store(scope) // before the count: a waiter that sees the count reads this scope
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
