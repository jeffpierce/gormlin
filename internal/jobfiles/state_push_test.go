package jobfiles

import (
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type topicLog struct {
	mu   sync.Mutex
	seen []seam.StateTopic
}

func (l *topicLog) Changed(topic seam.StateTopic, _ string, _ int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen = append(l.seen, topic)
}

func (l *topicLog) take() []seam.StateTopic {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.seen
	l.seen = nil
	return out
}

// The jobs home is where every job write passes, so it reports the views derived from it: every write moves the
// job list, a command or DAG job also moves the host-wide work count, a DAG job also moves the DAG snapshot and the
// alert list, and a goal also moves the alert list.
func TestJobWritesReportTheViewsDerivedFromThem(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	log := &topicLog{}
	s.SetStateChangeSink(log)
	if err := s.Write(Job{ID: "c", Kind: "command", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if got := log.take(); len(got) != 2 || got[0] != seam.StateTopicJobs || got[1] != seam.StateTopicGlobalWork {
		t.Fatalf("a command job moved %v, want jobs and the global work count", got)
	}
	if err := s.Write(Job{ID: "d", Kind: "dag", State: StateHeld}); err != nil {
		t.Fatal(err)
	}
	got := log.take()
	want := map[seam.StateTopic]bool{seam.StateTopicJobs: true, seam.StateTopicDAG: true, seam.StateTopicAlerts: true, seam.StateTopicGlobalWork: true}
	if len(got) != 4 || !want[got[0]] || !want[got[1]] || !want[got[2]] || !want[got[3]] {
		t.Fatalf("a dag job moved %v, want jobs, dag, alerts and the global work count", got)
	}
	// A blocked goal is an alert, so a goal write moves the alert list too.
	if err := s.Write(Job{ID: "g", Kind: "goal", State: StateHeld}); err != nil {
		t.Fatal(err)
	}
	if got := log.take(); len(got) != 2 || got[0] != seam.StateTopicJobs || got[1] != seam.StateTopicAlerts {
		t.Fatalf("a goal job moved %v, want jobs and alerts", got)
	}
	if err := s.Archive("c"); err != nil {
		t.Fatal(err)
	}
	// Placement reads the retained envelope before invalidating views, so a
	// command archive affects the same topics as a command write.
	if got := log.take(); len(got) != 2 || got[0] != seam.StateTopicJobs || got[1] != seam.StateTopicGlobalWork {
		t.Fatalf("a command archive moved %v, want jobs and the global work count", got)
	}
}
