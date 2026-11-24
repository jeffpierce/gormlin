package palace

// crosslink_mutation_request.go — request validation and the palace.crosslink diagnostics for
// gormlin.palace.crosslink.mutate.v1. Split from crosslink_mutation.go at a
// function boundary for the 300-line bound; that file's header governs both.
//
// Gormlin-native; nothing ported. The earlier implementation validates none of
// this on its cross surface — it accepts any relation string and refuses only a
// zero class — so nothing here is a port.
//
// The registry classifies active labels and gates inactive labels. Unregistered
// labels are stored as unclassified annotations.

import (
	"errors"
	"fmt"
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
		// Same-database edges belong to the graph-mutation command, and this
		// surface refuses rather than quietly writing a cross row that shadows
		// one of its claims.
		return errors.New("same_database_crosslink")
	}
	if in.SourceID < 1 || in.TargetID < 1 {
		return errors.New("endpoint_invalid")
	}
	if strings.TrimSpace(in.RelationType) == "" {
		return errors.New("wildcard_relation")
	}
	if len(in.RelationType) > maxGraphRelation || !utf8.ValidString(in.RelationType) {
		return errors.New("relation_invalid")
	}
	if in.Action == "link" {
		if in.Strength == nil || math.IsNaN(*in.Strength) || math.IsInf(*in.Strength, 0) || *in.Strength < 0 {
			// A strength above 1 is deliberately admitted: it is lifted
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

func crosslinkMutationClass(relationType string) (EdgeClass, error) {
	definition, err := LookupRelationType(relationType)
	if err != nil {
		return EdgeClassUnclassified, nil
	}
	if definition.Status == RelationStatusActive {
		return EdgeClassSemantic, nil
	}
	var active []string
	for _, registered := range relationTypeRegistry {
		if registered.Status == RelationStatusActive {
			active = append(active, registered.Type)
		}
	}
	message := fmt.Sprintf("Crosslink relation %q is inactive. Active registered relations are %s. Unregistered labels are accepted as annotations",
		relationType, strings.Join(active, ", "))
	return EdgeClassUnclassified, graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, message, "relation_gated")
}

// crosslinkDiagnostic is the palace.crosslink module's crosslink_mutate
// operation, traceable through `gormlin --debug=palace.crosslink` or the family
// through `--debug=palace` with no source edit. It records the database pair,
// the resulting revision, relation, class, counts, duration,
// outcome and the actual cause. Memory subjects, content, keywords, vectors and
// metadata never appear, and the ids are operation-scoped fields.
func (s *Store) crosslinkDiagnostic(in seam.PalaceCrosslinkMutation, class EdgeClass, result uint64,
	added, removed int64, outcome, cause string, started time.Time,
) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", string(seam.ModulePalaceCrosslink), "operation", "crosslink_mutate",
		"command_id", in.CommandID, "action", in.Action,
		"source_db", in.SourceDB, "source_id", in.SourceID, "target_db", in.TargetDB, "target_id", in.TargetID,
		"relation_type", in.RelationType, "class", class, "bidirectional", in.Bidirectional,
		"result_revision", result,
		"added", added, "removed", removed, "duration_ms", time.Since(started).Milliseconds(),
		"outcome", outcome, "cause", cause}
	logOutcome(s.log, outcome, "palace crosslink mutation", args...)
}
