package jobcontrol

import (
	"context"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestActiveCommandObservationBeyondFormerLimit(t *testing.T) {
	a := &Authority{live: make(map[seam.JobTarget]*execution)}
	for i := 0; i < 20; i++ {
		target := seam.JobTarget{JobID: seam.OpaqueID(fmt.Sprintf("job-%02d", i)), JobAttemptID: "attempt"}
		a.live[target] = &execution{job: seam.JobRecord{JobTarget: target}}
	}
	view, err := a.ReadActiveCommandJobs(context.Background())
	if err != nil || len(view.Jobs) != 20 || view.Truncated {
		t.Fatalf("jobs=%d truncated=%v err=%v", len(view.Jobs), view.Truncated, err)
	}
}
