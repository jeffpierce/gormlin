package conversation

import (
	"bytes"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func sameExecutionEnrollmentIntent(previous, current seam.WorkExecutionEnroll) bool {
	if previous.ParentRouteModel == nil || current.ParentRouteModel == nil ||
		!seam.SameRouteModelSelection(previous.ParentRouteModel.RouteModelIntent, current.ParentRouteModel.RouteModelIntent) {
		return false
	}
	current.ParentRouteModel = previous.ParentRouteModel
	current.ExpectedConfigRevision = previous.ExpectedConfigRevision
	left, leftErr := json.Marshal(previous)
	right, rightErr := json.Marshal(current)
	return leftErr == nil && rightErr == nil && bytes.Equal(left, right)
}
