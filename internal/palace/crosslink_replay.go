package palace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Exported fields keep these unexported types gob-serializable. The ordered
// database pair scopes a command without depending on the current writer.
type crosslinkReplayKey struct {
	SourceDB, TargetDB, CommandID string
}

type crosslinkReplayRecord struct {
	RequestDigest string
	Result        seam.PalaceCrosslinkReceipt
}

// Keep the historical field order and encoding so a classless retry of a
// semantic command matches its saved digest. The payload uses an integer class
// because EdgeClass itself marshals to a name. Validation rules out invalid floats.
func crosslinkReplayDigest(in seam.PalaceCrosslinkMutation, class EdgeClass) string {
	raw, _ := json.Marshal(struct {
		CommandID     string   `json:"command_id"`
		Action        string   `json:"action"`
		SourceDB      string   `json:"source_db"`
		SourceID      int64    `json:"source_id"`
		TargetDB      string   `json:"target_db"`
		TargetID      int64    `json:"target_id"`
		RelationType  string   `json:"relation_type"`
		Class         int      `json:"class"`
		Strength      *float64 `json:"strength,omitempty"`
		Bidirectional bool     `json:"bidirectional"`
	}{
		CommandID: in.CommandID, Action: in.Action, SourceDB: in.SourceDB, SourceID: in.SourceID,
		TargetDB: in.TargetDB, TargetID: in.TargetID, RelationType: in.RelationType,
		Class: int(class), Strength: in.Strength, Bidirectional: in.Bidirectional,
	})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func crosslinkReplayKeyFor(in seam.PalaceCrosslinkMutation) crosslinkReplayKey {
	return crosslinkReplayKey{SourceDB: in.SourceDB, TargetDB: in.TargetDB, CommandID: in.CommandID}
}

func copyCrosslinkResult(in seam.PalaceCrosslinkReceipt) seam.PalaceCrosslinkReceipt {
	if in.StoredStrength != nil {
		value := *in.StoredStrength
		in.StoredStrength = &value
	}
	if in.WrittenBy != nil {
		writer := *in.WrittenBy
		in.WrittenBy = &writer
	}
	return in
}

func cloneCrosslinkReplay(in map[crosslinkReplayKey]crosslinkReplayRecord) map[crosslinkReplayKey]crosslinkReplayRecord {
	if in == nil {
		return nil
	}
	out := make(map[crosslinkReplayKey]crosslinkReplayRecord, len(in))
	for key, record := range in {
		record.Result = copyCrosslinkResult(record.Result)
		out[key] = record
	}
	return out
}

func crosslinkReplayError(cause, message string) error {
	return graphError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryNever, message, cause)
}

// Historical writer keys were w1:<byte-length>:<principal>:<command-id>.
// A key may also be a bare command id, including one beginning with w1:.
func historicalCrosslinkKeyMatches(key, commandID string) bool {
	if key == commandID {
		return true
	}
	rest, ok := strings.CutPrefix(key, "w1:")
	if !ok {
		return false
	}
	length, rest, ok := strings.Cut(rest, ":")
	if !ok {
		return false
	}
	n, err := strconv.Atoi(length)
	return err == nil && n >= 0 && n < len(rest) && rest[n] == ':' && rest[n+1:] == commandID
}

// Historical receipts did not retain the rendered writer label. They cannot
// reproduce an exact result and are never silently ignored or keyed by writer.
func (c *crosslinkState) replayResult(in seam.PalaceCrosslinkMutation, digest string) (*seam.PalaceCrosslinkReceipt, error) {
	var historical *crosslinkMutationReceipt
	matches := 0
	for key, record := range c.legacyReceipts {
		if record.CommandID == "" {
			if historicalCrosslinkKeyMatches(key, in.CommandID) {
				return nil, crosslinkReplayError("crosslink_replay_uncertain", "The saved crosslink receipt does not identify a single matching change.")
			}
			continue
		}
		if record.CommandID != in.CommandID && !historicalCrosslinkKeyMatches(key, in.CommandID) {
			continue
		}
		if record.CommandID != in.CommandID || record.SourceDB == "" || record.TargetDB == "" {
			return nil, crosslinkReplayError("crosslink_replay_uncertain", "The saved crosslink receipt does not identify a single matching change.")
		}
		if record.SourceDB != in.SourceDB || record.TargetDB != in.TargetDB {
			continue
		}
		copy := record
		historical = &copy
		matches++
	}
	record, ok := c.replay[crosslinkReplayKeyFor(in)]
	if matches > 1 || matches != 0 && ok {
		return nil, crosslinkReplayError("crosslink_replay_uncertain", "More than one saved result matches this crosslink command.")
	}
	if historical != nil {
		if historical.RequestDigest != "" && historical.RequestDigest != digest {
			return nil, crosslinkReplayError("command_payload_conflict", "The crosslink command conflicts with a historical receipt.")
		}
		return nil, crosslinkReplayError("crosslink_replay_uncertain", "The original historical crosslink result cannot be reproduced exactly.")
	}
	if !ok {
		return nil, nil
	}
	if record.RequestDigest == "" || record.Result.CommandID != in.CommandID ||
		record.Result.SourceDB != in.SourceDB || record.Result.TargetDB != in.TargetDB {
		return nil, crosslinkReplayError("crosslink_replay_uncertain", "The saved crosslink result does not match this command.")
	}
	if record.RequestDigest != digest {
		return nil, crosslinkReplayError("command_payload_conflict", "The crosslink command conflicts with an existing receipt.")
	}
	result := copyCrosslinkResult(record.Result)
	return &result, nil
}

func (c *crosslinkState) rememberReplay(in seam.PalaceCrosslinkMutation, digest string, result seam.PalaceCrosslinkReceipt) {
	if c.replay == nil {
		c.replay = make(map[crosslinkReplayKey]crosslinkReplayRecord)
	}
	c.replay[crosslinkReplayKeyFor(in)] = crosslinkReplayRecord{RequestDigest: digest, Result: copyCrosslinkResult(result)}
}

// A record-only save is not a crosslink mutation and must not persist inferred
// row classes. The prior live state remains authoritative if the save fails.
func (s *Store) commitCrosslinkReplayOnlyLocked(candidate *crosslinkState) error {
	prior := s.crosslinks
	s.crosslinks = candidate
	if err := s.saveCatalogLocked(); err != nil {
		s.crosslinks = prior
		return err
	}
	return nil
}
