package joblifecycle

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

func TestOrphanDeleteExcludesFreshOwnerAndNotifiesAfterServiceUnlock(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	defer jobs.Close()
	if err = files.WriteJSON(jobfiles.KindFolder("fixture")+"/one"+jobfiles.ReviewExt, "preserve"); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	ownerDone, err := jobs.BeginOwnerOperation(context.Background(), "one")
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Delete("one", "operator"); err == nil {
		ownerDone()
		t.Fatal("orphan delete ignored fresh owner")
	}
	var retained string
	if err = files.ReadJSON(jobfiles.KindFolder("fixture")+"/one"+jobfiles.ReviewExt, &retained); err != nil || retained != "preserve" {
		ownerDone()
		t.Fatalf("orphan evidence changed: %q %v", retained, err)
	}
	ownerDone()
	jobs.SetStateChangeSink(reenterDeleteSink{svc, jobs})
	done := make(chan error, 1)
	go func() { done <- svc.Delete("one", "operator") }()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("orphan notification reentry blocked on service or placement owner")
	}
	if err = files.ReadJSON(jobfiles.KindFolder("fixture")+"/one"+jobfiles.ReviewExt, &retained); !jobfiles.IsMissing(err) {
		t.Fatalf("orphan was not removed: %v", err)
	}
}
