package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

func routeModelPointer(choice seam.RouteModelCoordinate) *seam.RouteModelCoordinate {
	if choice == (seam.RouteModelCoordinate{}) {
		return nil
	}
	return &choice
}

func nativeCatalogSelectionValid(query seam.NativeCatalogQuery, snapshot seam.NativeCatalogSnapshot) bool {
	if query.RouteModel == (seam.RouteModelIntent{}) {
		return query.ModelBindingID != "" && query.ModelBindingID == snapshot.Binding.ModelBindingID &&
			snapshot.RouteModel == (seam.RouteModelCoordinate{})
	}
	return query.ModelBindingID == "" && snapshot.Binding.ModelBindingID == "" &&
		query.RouteModel.SelectionComplete() && query.RouteModel.ExecutionMode == seam.ExecutionModeNativeAgent &&
		sameNativeCatalogModelSelection(snapshot.RouteModel.RouteModelIntent, query.RouteModel) &&
		snapshot.RouteModel.RouteModelIntent.Complete() && snapshot.RouteModel.ExecutionMode == seam.ExecutionModeNativeAgent &&
		snapshot.RouteModel.ProvenanceValid() &&
		snapshot.RouteModel.BindingProjection() == snapshot.Binding
}

func nativeCatalogSourceMatches(receipt seam.Receipt, snapshot seam.NativeCatalogSnapshot) bool {
	if snapshot.RouteModel == (seam.RouteModelCoordinate{}) {
		return receipt.ActualRouteModel == nil
	}
	return receipt.ActualRouteModel != nil && receipt.ActualBinding != nil &&
		receipt.ActualRouteModel.RouteModelIntent.Complete() && receipt.ActualRouteModel.ProvenanceValid() &&
		receipt.ActualRouteModel.BindingProjection() == *receipt.ActualBinding &&
		sameNativeCatalogModelSelection(receipt.ActualRouteModel.RouteModelIntent, snapshot.RouteModel.RouteModelIntent) &&
		sameNativeCatalogBinding(receipt.ActualRouteModel.BindingProjection(), snapshot.Binding)
}
