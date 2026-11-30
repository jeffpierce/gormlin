package palace

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A read of the index activity that lands while the store is written reports
// the wait on the store lock as its own measurement. The observation does no
// I/O, so without it a slow read is filed as "palace index" work and names the
// wrong cause (cmd/gormlin/global_work.go).
func TestReadIndexActivityMeasuresTheStoreLockWait(t *testing.T) {
	store := &Store{}
	service := newIndexService(context.Background(), store)
	defer service.Close()

	store.mu.Lock()
	got := make(chan seam.PalaceIndexActivitySnapshot, 1)
	errs := make(chan error, 1)
	go func() {
		snapshot, err := service.ReadIndexActivity(context.Background())
		if err != nil {
			errs <- err
			return
		}
		got <- snapshot
	}()
	time.Sleep(60 * time.Millisecond)
	store.mu.Unlock()

	select {
	case err := <-errs:
		t.Fatal(err)
	case snapshot := <-got:
		if snapshot.StoreLockWaitMS < 20 {
			t.Fatalf("store lock wait = %dms, want the 60ms hold to be measured", snapshot.StoreLockWaitMS)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("index activity read did not return after the store lock was released")
	}
}
