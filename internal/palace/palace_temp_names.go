package palace

// palace_temp_names.go - the one definition of the temp files the palace
// writes beside its databases, and the one matcher for them (gormlin_bugs:605).
//
// There are four shapes, and only these:
//
//	<db>.gob.checkpoint.tmp                      checkpoint temp, the old fixed name
//	<db>.<sequence>-<16 hex>.gob.checkpoint.tmp  checkpoint temp, one per attempt (checkpointTempPath)
//	<db>.gob.wal.tmp                             journal temp, the old fixed name
//	<db>.gob.wal.<16 hex>.tmp                    journal temp, one per write (journalTempPath)
//
// The writers build their names here. Open deletes a leftover that
// parsePalaceTemp accepts (store_open_stale_tmp.go) and Backup skips one
// (backup.go). <db> must be a name validName accepts, <sequence> decimal and the
// nonce 16 lowercase hex digits, exactly as written. No real file matches: a
// snapshot ends in .gob, a journal in .gob.wal, and the catalog's temp is
// _gormlin-meta.gob.tmp.

import (
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	journalFileSuffix    = ".gob.wal"
	checkpointTempSuffix = ".gob.checkpoint.tmp"
	journalTempSuffix    = ".tmp" // after <db>.gob.wal, or <db>.gob.wal.<nonce>
)

// tempNonce is 64 random bits as 16 lowercase hex digits.
func tempNonce() string {
	var nonce [8]byte
	rand.Read(nonce[:]) // crypto/rand.Read never returns an error (Go 1.24+); it aborts the process instead
	return hex.EncodeToString(nonce[:])
}

// checkpointTempPath is a temp name no other checkpoint attempt uses: the
// sequence the attempt encodes and 64 random bits.
func checkpointTempPath(dir, database string, sequence uint64) string {
	return filepath.Join(dir, database+"."+strconv.FormatUint(sequence, 10)+"-"+tempNonce()+checkpointTempSuffix)
}

// journalTempPath is a temp name no other write of journal (a <db>.gob.wal
// path) uses.
func journalTempPath(journal string) string { return journal + "." + tempNonce() + journalTempSuffix }

// palaceTemp is what parsePalaceTemp read from a temp file's name.
type palaceTemp struct {
	database string // the database it was written for
	writer   string // "checkpoint" or "journal_write"
}

// parsePalaceTemp reports whether name (a base name, no directory) has one of
// the four temp shapes above, and for which database. Anything else is false.
func parsePalaceTemp(name string) (palaceTemp, bool) {
	if rest, ok := strings.CutSuffix(name, checkpointTempSuffix); ok {
		if db, attempt, ok := cutLastDot(rest); ok && isCheckpointAttempt(attempt) && validName(db) {
			return palaceTemp{database: db, writer: "checkpoint"}, true
		}
		return palaceTemp{database: rest, writer: "checkpoint"}, validName(rest)
	}
	rest, ok := strings.CutSuffix(name, journalTempSuffix)
	if !ok {
		return palaceTemp{}, false
	}
	if db, ok := strings.CutSuffix(rest, journalFileSuffix); ok {
		return palaceTemp{database: db, writer: "journal_write"}, validName(db)
	}
	journal, nonce, ok := cutLastDot(rest)
	if !ok || !isTempNonce(nonce) {
		return palaceTemp{}, false
	}
	db, ok := strings.CutSuffix(journal, journalFileSuffix)
	return palaceTemp{database: db, writer: "journal_write"}, ok && validName(db)
}

func cutLastDot(s string) (before, after string, ok bool) {
	i := strings.LastIndexByte(s, '.')
	if i < 0 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

// isCheckpointAttempt is "<sequence>-<16 hex>".
func isCheckpointAttempt(s string) bool {
	sequence, nonce, ok := strings.Cut(s, "-")
	if !ok || sequence == "" {
		return false
	}
	_, err := strconv.ParseUint(sequence, 10, 64)
	return err == nil && isTempNonce(nonce)
}

func isTempNonce(s string) bool {
	if len(s) != 16 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
