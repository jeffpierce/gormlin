package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// The accepted observation, not an empty binding ID, identifies a v2 send.
func sameRouteModelIdentity(a, b *seam.RouteModelCoordinate) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return seam.EqualRouteModelCoordinates(a, b)
}

func sameSendRouteIntent(a, b *seam.RouteModelIntent) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func validAcceptedSendSelection(command seam.SendCommand, accepted seam.Accepted) bool {
	if command.RouteModel == nil {
		return command.ModelBindingID != "" && accepted.SelectedRouteModel == nil &&
			accepted.SelectedBinding.ModelBindingID == command.ModelBindingID
	}
	return command.ModelBindingID == "" && command.RouteModel.Complete() &&
		accepted.SelectedRouteModel != nil && accepted.SelectedRouteModel.RouteModelIntent == *command.RouteModel &&
		accepted.SelectedRouteModel.ProvenanceValid() &&
		accepted.SelectedBinding == accepted.SelectedRouteModel.BindingProjection()
}
