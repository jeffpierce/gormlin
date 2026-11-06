package contextplan

// Summary-source views name the projection a saved summary cursor was built
// on. The summarizer reads the canonical source text; both views below are
// that text (they differed only for a host-sealed prior, which no longer
// exists). Views of the retired retained-source envelope, exact-spans-v1 and
// opaque-literals-v1, are not valid: their saved offsets index a projection
// this build cannot rebuild.
const (
	SourceViewHistorical = "historical-source-v1"
	SourceViewCanonical  = "canonical-v1"
)

// ValidSourceView reports a view this build can prepare.
func ValidSourceView(view string) bool {
	return view == SourceViewHistorical || view == SourceViewCanonical
}
