package jobfiles

import (
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// An owner that acts on job-file changes is told the kind of every write, through any wrapper of the root,
// and nothing once it stops.
func TestChangeObserversAreToldEveryWrite(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	writer := New(files, nil)
	defer writer.Close()
	observer := New(files, nil)
	defer observer.Close()
	var mu sync.Mutex
	var kinds []string
	stop := observer.ObserveChanges(func(kind string) { mu.Lock(); kinds = append(kinds, kind); mu.Unlock() })
	if err := writer.Write(Job{ID: "run-one", Kind: "dag", Title: "one", State: StateRunning, CreatedAt: time.Now().UTC(), Body: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := append([]string(nil), kinds...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "dag" {
		t.Fatalf("observer was told %v, want [dag]", got)
	}
	stop()
	if err := writer.Write(Job{ID: "run-two", Kind: "dag", Title: "two", State: StateRunning, CreatedAt: time.Now().UTC(), Body: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(kinds) != 1 {
		t.Fatalf("a stopped observer was told %v", kinds)
	}
}
