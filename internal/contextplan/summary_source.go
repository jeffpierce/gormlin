package contextplan

// Summary-source views name the projection a saved summary cursor was built
// on, and so the source bytes its offsets index. The two v1 views are the
// plain source of ef0e2c986 and earlier (they differed only for a host-sealed
// prior, which no longer exists); a cursor saved under one is resumed with
// that source and the summary prompt it was fitted with. The attributed view
// (brief-v2) adds who wrote each block and when its row was accepted; v3
// keeps that attribution but omits repeated tool JSON for new summaries. Views of the retired retained-source envelope,
// exact-spans-v1 and opaque-literals-v1, are not valid: their saved offsets
// index a projection this build cannot rebuild.
const (
	SourceViewHistorical = "historical-source-v1"
	SourceViewCanonical  = "canonical-v1"
	SourceViewAttributed = "attributed-source-v2"
	SourceViewOnce       = "attributed-source-v3"
)

// ValidSourceView reports a view this build can prepare.
func ValidSourceView(view string) bool {
	return LegacySourceView(view) || view == SourceViewAttributed || view == SourceViewOnce
}

// LegacySourceView reports a v1 view: unattributed source, legacy prompt.
func LegacySourceView(view string) bool {
	return view == SourceViewHistorical || view == SourceViewCanonical
}
