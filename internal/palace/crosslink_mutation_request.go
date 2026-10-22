package palace

// crosslink_mutation_request.go — request validation, the normalized request
// digest and the palace.crosslink diagnostics for
// gormlin.palace.crosslink.mutate.v1. Split from crosslink_mutation.go at a
// function boundary for the 300-line bound; that file's header governs both.
//
// W-native; no quarry provenance. The quarry validates none of this on its cross
// surface — dbmanager_cross.go accepts any relation string and refuses only a
// zero class — so nothing here is a port.
//
// The registry is write admission for this surface
// (palace-crosslink.v1.md "Relation registry"): an unregistered relation is
// reported unregistered and a gated one gated, never "unknown", and neither is
// storable as a cross claim. That does not narrow palace-graph-mutation.v1.md,
// whose same-database command still accepts any nonblank UTF-8 relation.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// crosslinkCommandPath is the CreatedBy every row this command writes carries.
// It names the native command path and asserts no person or agent identity,
// which is also what makes graph_typed_edge_lift.go read a lifted row's
// provenance source as operator rather than migration.
const crosslinkCommandPath = "palace.crosslink.mutate"

// crosslinkMutationDigestInput is the exact normalized request the digest is
// taken over. Field order and names are the digest: a payload that differs in
// any of them is a different request at the same command key and refuses.
type crosslinkMutationDigestInput struct {
	CommandID        string   `json:"command_id"`
	Action           string   `json:"action"`
	SourceDB         string   `json:"source_db"`
	SourceID         int64    `json:"source_id"`
	TargetDB         string   `json:"target_db"`
	TargetID         int64    `json:"target_id"`
	RelationType     string   `json:"relation_type"`
	Class            int      `json:"class"`
	ExpectedRevision uint64   `json:"expected_revision"`
	Strength         *float64 `json:"strength,omitempty"`
	Bidirectional    bool     `json:"bidirectional"`
}

// validateCrosslinkMutation returns nil or an error whose text is the exact
// refusal cause, so every ERR-PROTOCOL-UNQUALIFIED carries a code a log can be
// grepped for rather than prose.
func validateCrosslinkMutation(in seam.PalaceCrosslinkMutation) error {
	if in.CommandID == "" || strings.TrimSpace(in.CommandID) == "" ||
		len([]byte(in.CommandID)) > crosslinkCommandIDLimit || !utf8.ValidString(in.CommandID) {
		return errors.New("command_id_invalid")
	}
	if in.Action != "link" && in.Action != "unlink" {
		return errors.New("action_unsupported")
	}
	if !crosslinkDatabaseNameOK(in.SourceDB) || !crosslinkDatabaseNameOK(in.TargetDB) {
		return errors.New("database_invalid")
	}
	if in.SourceDB == in.TargetDB {
		// Same-database edges belong to palace-graph-mutation.v1.md, and this
		// surface refuses rather than quietly writing a cross row that shadows
		// one of its claims.
		return errors.New("same_database_crosslink")
	}
	if in.SourceID < 1 || in.TargetID < 1 {
		return errors.New("endpoint_invalid")
	}
	if in.ExpectedRevision == nil {
		return errors.New("expected_revision_required")
	}
	if err := validateCrosslinkRelation(in.RelationType); err != nil {
		return err
	}
	if err := validateCrosslinkClass(in.Class); err != nil {
		return err
	}
	if in.Action == "link" {
		if in.Strength == nil || math.IsNaN(*in.Strength) || math.IsInf(*in.Strength, 0) || *in.Strength < 0 {
			// A strength above 1 is deliberately admitted: ruling 22 lifts it
			// to confidence 1 and keeps the exact number in the receipt.
			return errors.New("strength_invalid")
		}
	} else if in.Strength != nil {
		return errors.New("unlink_strength_present")
	}
	return nil
}

func crosslinkDatabaseNameOK(name string) bool {
	return name != "" && validName(name) && utf8.ValidString(name) && len([]byte(name)) <= maxInstructionDatabase
}

// validateCrosslinkRelation applies the wire bound first and the frozen registry
// second. An empty relation is the wildcard this surface never accepts, on link
// or unlink: an unlink names one exact tuple, class included.
func validateCrosslinkRelation(relationType string) error {
	if relationType == "" || strings.TrimSpace(relationType) == "" {
		return errors.New("wildcard_relation")
	}
	if len([]byte(relationType)) > maxGraphRelation || !utf8.ValidString(relationType) {
		return errors.New("relation_invalid")
	}
	definition, err := LookupRelationType(relationType)
	if err != nil {
		return errors.New("relation_unregistered")
	}
	if definition.Status != RelationStatusActive {
		return errors.New("relation_gated")
	}
	return nil
}

// validateCrosslinkClass admits the semantic class only. A value outside the
// table is an unknown class; a known non-semantic class is refused by name,
// because a citation-class cross row belongs to the citation reconciliation
// repair through the same store owner and not to this command.
func validateCrosslinkClass(class int) error {
	switch EdgeClass(class) {
	case EdgeClassSemantic:
		return nil
	case EdgeClassUnclassified, EdgeClassCitation, EdgeClassSimilarity, EdgeClassSuggestion:
		return errors.New("class_not_semantic")
	default:
		return errors.New("unknown_class")
	}
}

func crosslinkMutationDigest(in seam.PalaceCrosslinkMutation) string {
	raw, _ := json.Marshal(crosslinkMutationDigestInput{CommandID: in.CommandID, Action: in.Action,
		SourceDB: in.SourceDB, SourceID: in.SourceID, TargetDB: in.TargetDB, TargetID: in.TargetID,
		RelationType: in.RelationType, Class: in.Class, ExpectedRevision: *in.ExpectedRevision,
		Strength: in.Strength, Bidirectional: in.Bidirectional})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// crosslinkDiagnostic is the palace.crosslink module's crosslink_mutate
// operation, traceable through `gormlin --debug=palace.crosslink` or the family
// through `--debug=palace` with no source edit. It records the database pair,
// the requested and resulting revision, relation, class, counts, duration,
// outcome and the actual cause. Memory subjects, content, keywords, vectors and
// metadata never appear, and the ids are operation-scoped fields.
func (s *Store) crosslinkDiagnostic(in seam.PalaceCrosslinkMutation, requested, result uint64,
	added, removed int64, outcome, cause string, started time.Time,
) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", string(seam.ModulePalaceCrosslink), "operation", "crosslink_mutate",
		"command_id", in.CommandID, "action", in.Action,
		"source_db", in.SourceDB, "source_id", in.SourceID, "target_db", in.TargetDB, "target_id", in.TargetID,
		"relation_type", in.RelationType, "class", in.Class, "bidirectional", in.Bidirectional,
		"requested_revision", requested, "result_revision", result,
		"added", added, "removed", removed, "duration_ms", time.Since(started).Milliseconds(),
		"outcome", outcome, "cause", cause}
	if outcome == "applied" || outcome == "replay" || outcome == "already_present" {
		s.log.Info("palace crosslink mutation", args...)
		return
	}
	s.log.Warn("palace crosslink mutation", args...)
}

// crosslinkRetentionDiagnostic reports the receipt family's population before
// and after, how many were evicted, the oldest retained instant, and an
// overflow that the 24-hour floor deliberately left in place — the observation
// contracts/catalog/command-receipt-retention.v1.md requires. Command ids of
// evicted receipts are not listed; the population facts are.
func (s *Store) crosslinkRetentionDiagnostic(in seam.PalaceCrosslinkMutation, outcome crosslinkEvictionOutcome) {
	if s == nil || s.log == nil || (outcome.evicted == 0 && !outcome.overflow) {
		return
	}
	args := []any{"module", string(seam.ModulePalaceCrosslink), "operation", "crosslink_receipt_retention",
		"family", crosslinkReceiptFamily, "command_id", in.CommandID,
		"population_before", outcome.populationBefore, "population_after", outcome.populationAfter,
		"evicted", outcome.evicted, "inside_floor", outcome.insideFloor,
		"oldest_retained", outcome.oldestRetained, "bound", crosslinkReceiptBound,
		"overflow", outcome.overflow}
	if outcome.overflow {
		s.log.Warn("palace crosslink receipt retention", args...)
		return
	}
	s.log.Info("palace crosslink receipt retention", args...)
}
