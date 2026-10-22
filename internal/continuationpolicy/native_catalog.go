package continuationpolicy

import "github.com/jeffpierce/gormlin/internal/seam"

func decideCatalogRefresh(ev seam.ContinuationEvidence, d seam.ContinuationDecision, snapshot *seam.ContinuationSnapshot) (seam.ContinuationDecision, *seam.TypedError) {
	r, rec := ev.NativeCatalogRefresh, snapshot.Receipt
	fail := func() (seam.ContinuationDecision, *seam.TypedError) {
		failure := Failure("Accepted native tool refresh no longer matches the saved native conversation; no new provider context was started.")
		failure.Code = seam.CodeNativeCatalogStale
		return seam.ContinuationDecision{}, failure
	}
	if r.CommandID == "" || r.ReceiptID == "" || r.SourceReceiptID == "" || r.SourceSessionID == "" || r.HeadID != d.SourceHead || r.Generation != d.SourceGeneration || r.Snapshot.Binding != ev.Binding || !exactCatalogRouteModel(r.Snapshot.RouteModel, ev.RouteModel) || r.Snapshot.NativeHome != ev.NativeHome || r.Snapshot.Tools.Digest == "" || r.Snapshot.ConfigRevision == 0 || ev.NativeHome.IsZero() {
		return fail()
	}
	if rec == nil || rec.ActualBinding == nil || rec.ReceiptID != r.SourceReceiptID || rec.ProviderSession == nil || rec.ProviderSession.ProviderSessionID != r.SourceSessionID || len(ev.History.Entries) == 0 {
		return fail()
	}
	// Reuse all completed-session affinity checks before selecting explicit import.
	qualified, failure := decideManagedCompleted(ev, d, rec)
	if failure != nil {
		return seam.ContinuationDecision{}, failure
	}
	if qualified.Mode != seam.ContinuationResume {
		return fail()
	}
	d.SourceReceipt = rec.ReceiptID
	d.Mode, d.Reason = seam.ContinuationImport, "operator_refreshed_native_tools"
	d.NativeCatalogRefresh = r
	return d, nil
}

func exactCatalogRouteModel(snapshot seam.RouteModelCoordinate, selected *seam.RouteModelCoordinate) bool {
	if selected == nil {
		return snapshot == (seam.RouteModelCoordinate{})
	}
	return seam.EqualNativeCatalogRouteCoordinate(snapshot, *selected)
}
