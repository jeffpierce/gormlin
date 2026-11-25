package goalruntime

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type memorySidecars struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (m *memorySidecars) ReadSidecar(id, ext string, v any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.files[id+ext]
	if !ok {
		return os.ErrNotExist
	}
	return json.Unmarshal(raw, v)
}

func (m *memorySidecars) WriteSidecar(id, ext string, v any) error {
	raw, err := json.Marshal(v)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[id+ext] = raw
	return err
}

// A paused span is not counted, and a new process reads the saved total: the
// previous process's span ended where it was last banked.
func TestActiveTimeCountsActiveSpansAndSurvivesRestart(t *testing.T) {
	sidecars := &memorySidecars{files: map[string][]byte{}}
	clock := func() *activeClock {
		return &activeClock{store: goals.NewStore(nil, nil, nil), goals: map[seam.OpaqueID]*activeGoal{}, sidecars: sidecars}
	}
	first := clock()
	if got := first.reading("g"); got.Known {
		t.Fatalf("a goal never seen active has no active time: %+v", got)
	}
	first.observe("g", seam.GoalActive, false, "test")
	time.Sleep(50 * time.Millisecond)
	first.observe("g", seam.GoalPaused, false, "test")
	time.Sleep(200 * time.Millisecond)
	got := first.reading("g")
	if !got.Known || got.ActiveMS < 50 || got.ActiveMS >= 200 {
		t.Fatalf("active time after a 50 ms span and a 200 ms pause = %+v", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var saved activeTimeRecord
		if sidecars.ReadSidecar("g", ".activetime", &saved) == nil && saved.ActiveMS == got.ActiveMS {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("active time was not saved; want %d ms", got.ActiveMS)
		}
		time.Sleep(10 * time.Millisecond)
	}
	second := clock()
	if again := second.reading("g"); !again.Saved || again.ActiveMS != got.ActiveMS || again.Open {
		t.Fatalf("restarted reading = %+v, want the saved %d ms", again, got.ActiveMS)
	}
}
