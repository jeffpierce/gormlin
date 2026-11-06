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
// job list, a DAG job also moves the DAG snapshot and the alert list, and a goal also moves the alert list.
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
	if got := log.take(); len(got) != 1 || got[0] != seam.StateTopicJobs {
		t.Fatalf("a command job moved %v, want only jobs", got)
	}
	if err := s.Write(Job{ID: "d", Kind: "dag", State: StateHeld}); err != nil {
		t.Fatal(err)
	}
	got := log.take()
	want := map[seam.StateTopic]bool{seam.StateTopicJobs: true, seam.StateTopicDAG: true, seam.StateTopicAlerts: true}
	if len(got) != 3 || !want[got[0]] || !want[got[1]] || !want[got[2]] {
		t.Fatalf("a dag job moved %v, want jobs, dag and alerts", got)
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
	if got := log.take(); len(got) != 3 {
		t.Fatalf("an archive (kind unknown) moved %v, want every derived view", got)
	}
}
