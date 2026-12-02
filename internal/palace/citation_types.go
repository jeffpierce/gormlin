package palace

// citationsProjectionName is used in citation read diagnostics.
const citationsProjectionName = "citations"

// CitationPosting is one desired citation: Source cites Target. Source and
// Target may be in different databases.
type CitationPosting struct {
	Source MemoryRef
	Target MemoryRef
}

// ResolvedRefs is the parser-resolution result for one memory: what its text
// cites, split by whether the target exists in the borrowed scope. Callers
// distinguish a missing in-scope target from an unchecked out-of-scope one.
type ResolvedRefs struct {
	Source   MemoryRef
	Resolved []MemoryRef // target exists in the named, in-scope database
	Dangling []MemoryRef // well-formed, names a known database, target absent
	SelfRefs int         // references to Source itself, excluded
}

// CitationQuarantineStatus distinguishes an unobserved quarantine from an
// audited count of zero.
type CitationQuarantineStatus string

const (
	// CitationQuarantineNotObserved is the only value v1 ever reports: no Gormlin
	// subsystem observes citation-class quarantine yet (that report is a
	// maintenance-audit item owned by authority maintenance,
	// later).
	CitationQuarantineNotObserved CitationQuarantineStatus = "not-observed"
)
