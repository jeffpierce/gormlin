package seam

// StandingAgentDuplicateEvidence is bounded evidence captured at the Palace
// producer, not a parsed error message. Entry IDs retain the producer order.
// Total may be greater than the eight IDs kept here.
type StandingAgentDuplicateEvidence struct {
	Total    int
	Count    int
	EntryIDs [8]int64
}
