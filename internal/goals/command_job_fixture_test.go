package goals

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func retainCommandFixture(t *testing.T, h *homes.Homes, target seam.JobTarget) {
	t.Helper()
	body, err := json.Marshal(struct {
		Record seam.JobRecord `json:"record"`
	}{Record: seam.JobRecord{JobTarget: target}})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Jobs.Write(jobfiles.Job{ID: string(target.JobID), Kind: "command", State: jobfiles.StateRunning, Body: body}); err != nil {
		t.Fatal(err)
	}
}
