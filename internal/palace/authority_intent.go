// ported from gormlin-app internal/palace/authority_intent.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; ports verbatim. AuthorityIntent and
// DefaultAuthorityIntent are declared once here and imported by the crosslink
// owner's expansion policy rather than redeclared. Degrading an unrecognized
// intent to current and warning is the authority stage's own responsibility
// (authority_stage.go/authority_projection.go), not this value type's
// Validate; Validate stays the quarry's strict two-value gate.
package palace

import "fmt"

// AuthorityIntent selects the authority view used by a query. Callers pass
// this value explicitly; the intent is never inferred from query text.
//
// AuthorityIntentCurrent is the default: the search index is current truth,
// so documents excluded by the authority projection stay excluded.
// AuthorityIntentHistorical includes excluded documents and enables lineage
// walks so callers can inspect historical authority state.
type AuthorityIntent string

const (
	// AuthorityIntentCurrent uses the current authority projection. Excluded
	// documents stay excluded, and lineage walks are not enabled.
	AuthorityIntentCurrent AuthorityIntent = "current"

	// AuthorityIntentHistorical includes documents excluded from the current
	// authority projection and enables lineage walks.
	AuthorityIntentHistorical AuthorityIntent = "historical"

	// DefaultAuthorityIntent is the explicit default for authority queries.
	DefaultAuthorityIntent AuthorityIntent = AuthorityIntentCurrent
)

// Validate accepts only the two explicit authority intents. It does not
// normalize values or inspect any query text.
func (intent AuthorityIntent) Validate() error {
	switch intent {
	case AuthorityIntentCurrent, AuthorityIntentHistorical:
		return nil
	default:
		return fmt.Errorf("palace: invalid authority intent %q", intent)
	}
}
