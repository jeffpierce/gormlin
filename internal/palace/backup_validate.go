package palace

// backup_validate.go — strict, action-specific validation of
// seam.PalaceBackupMutation. Every request names its databases explicitly,
// 1 to 64 of them, each catalogued and validated exactly as graph query
// validates a database name (palace-backup.v1.md "Identity and wire shape").
// A field belonging to another action is refused, not ignored.

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sort"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	backupMaxDatabases    = 64
	backupMaxCommandIDLen = 128
)

func validCommandID(id string) bool {
	return id != "" && len([]byte(id)) <= backupMaxCommandIDLen && utf8.ValidString(id)
}

// normalizedDatabases validates and returns the sorted, deduplicated
// database list a backup or rehearse command names.
func normalizedDatabases(databases []string) ([]string, error) {
	if len(databases) == 0 {
		return nil, backupProtocolError("a Palace backup command must name at least one database")
	}
	if len(databases) > backupMaxDatabases {
		return nil, backupProtocolError("a Palace backup command names too many databases (max 64)")
	}
	seen := make(map[string]struct{}, len(databases))
	out := make([]string, 0, len(databases))
	for _, database := range databases {
		if !validName(database) {
			return nil, backupProtocolError("a named Palace database is invalid")
		}
		if _, dup := seen[database]; dup {
			return nil, backupProtocolError("a Palace backup command names one database twice")
		}
		seen[database] = struct{}{}
		out = append(out, database)
	}
	sort.Strings(out)
	return out, nil
}

// validBackupMutation enforces the action-specific field shape before any
// work starts. Fields belonging to another action are refused rather than
// silently ignored.
func validBackupMutation(in seam.PalaceBackupMutation) error {
	if !validCommandID(in.CommandID) {
		return backupProtocolError("a Palace backup command id is invalid")
	}
	switch in.Action {
	case "backup":
		if in.SetID != "" || in.TargetDir != "" {
			return backupProtocolError("a backup action must not name a set id or a target directory")
		}
	case "restore":
		if len(in.Databases) != 0 || len(in.ExpectedGeneration) != 0 {
			return backupProtocolError("a restore action must not name databases or an expected generation")
		}
		if in.SetID == "" {
			return backupProtocolError("a restore action must name a set id")
		}
		if in.TargetDir == "" {
			return backupProtocolError("a restore action must name a target directory")
		}
	case "rehearse":
		if in.SetID != "" || len(in.ExpectedGeneration) != 0 {
			return backupProtocolError("a rehearsal action must not name a set id or an expected generation")
		}
		if in.TargetDir == "" {
			return backupProtocolError("a rehearsal action must name a target directory")
		}
	default:
		return backupProtocolError("unsupported Palace backup action")
	}
	for database, digest := range in.ExpectedGeneration {
		if !validName(database) || digest == "" || !utf8.ValidString(digest) {
			return backupProtocolError("an expected generation entry is invalid")
		}
	}
	return nil
}

// backupRequestDigest normalizes and digests the exact request shape for
// replay comparison — the same command id with a different payload is a
// conflict, not a second receipt.
func backupRequestDigest(in seam.PalaceBackupMutation) string {
	normalized := struct {
		Action             string
		Databases          []string
		ExpectedGeneration map[string]string
		SetID              string
		TargetDir          string
	}{Action: in.Action, Databases: append([]string(nil), in.Databases...), ExpectedGeneration: in.ExpectedGeneration, SetID: in.SetID, TargetDir: in.TargetDir}
	sort.Strings(normalized.Databases)
	raw, _ := json.Marshal(normalized)
	sum := sha256.Sum256(raw)
	return hexEncode(sum[:])
}

func requireSetID(id string) error {
	if id == "" || !utf8.ValidString(id) {
		return backupProtocolError("a Palace backup verify query must name a set id")
	}
	return nil
}

var errBackupPersistFailed = errors.New("palace: backup receipt could not be persisted")
