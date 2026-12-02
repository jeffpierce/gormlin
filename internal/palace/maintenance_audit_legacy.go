package palace

import (
	"crypto/sha256"
	"encoding/hex"
)

const maintenanceLegacySampleLimit = 8

// maintenanceLegacyEdges holds counts and a bounded sample from a single
// database view. It retains only row coordinates and classifier reason codes.
type maintenanceLegacyEdges struct {
	unclassified, classifiedOnRead, ambiguous int
	samples                                   []maintenanceLegacySample
}

type maintenanceLegacySample struct {
	SourceID       int64  `json:"source_id"`
	TargetID       int64  `json:"target_id"`
	RelationSHA256 string `json:"relation_sha256"`
	Reason         string `json:"reason"`
}

func (d *maintenanceLegacyEdges) observe(database string, edge Edge) {
	storedUnclassified := edge.Class == EdgeClassUnclassified
	if storedUnclassified {
		d.unclassified++
	}
	// The shared classifier borrows the row. The diagnostic retains no metadata.
	class, _, refusal := legacyRowClass(LegacyRowFromEdge(database, edge))
	if refusal == nil {
		if storedUnclassified && class != EdgeClassUnclassified {
			d.classifiedOnRead++
		}
		return
	}
	d.ambiguous++
	if len(d.samples) < maintenanceLegacySampleLimit {
		// Legacy labels can contain arbitrary text. Fingerprint the label to
		// identify the row without copying that text into the log.
		digest := sha256.Sum256([]byte(edge.RelationType))
		d.samples = append(d.samples, maintenanceLegacySample{
			SourceID: edge.SourceID, TargetID: edge.TargetID,
			RelationSHA256: hex.EncodeToString(digest[:]), Reason: refusal.Reason,
		})
	}
}
