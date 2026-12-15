package workexecution

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBoundedErrorNamesAStoreRefusalThatWrapsNothing(t *testing.T) {
	got := boundedError(&jobs.Error{Code: seam.CodeJobConflict, Message: "job result publication identity changed"})
	if !strings.Contains(got, "job result publication identity changed") {
		t.Fatalf("a store refusal was summarized as %q", got)
	}
}
