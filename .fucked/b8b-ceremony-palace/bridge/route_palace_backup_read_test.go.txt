package bridge

// route_palace_backup_read_test.go — W-native; no quarry provenance. A NAMED SPLIT of
// route_palace_backup_test.go at the read/write boundary, for CLAUDE.md's 300-line
// bound. Same header as that file; the stubs, the deps and the send helper are shared
// from it.
//
// This half carries the two QUERIES (list and verify), the unwired refusal for all three
// verbs, the leaf's own cause_type, and the command/query kind split. The other half
// carries the three command actions and the unknown-action refusal.

import (
	"context"
	"log/slog"
	"testing"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// list reaches ListBackups with its optional narrowing, and every summary row reaches
// the page unchanged.
func TestPalaceBackupListReachesTheServiceAndCarriesItsRows(t *testing.T) {
	service := &recordingPalaceBackup{}
	post := sendPalaceBackup(t, palaceBackupDeps(t, service), KindQuery, SchemaPalaceBackupList,
		map[string]any{"database": "prime"})
	if len(service.lists) != 1 || service.lists[0].Database != "prime" {
		t.Fatalf("the list query did not reach the service intact: %+v", service.lists)
	}
	outer, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("unexpected payload type %T", post.payload)
	}
	result, ok := outer.Inner.(seam.PalaceBackupListResult)
	if !ok {
		t.Fatalf("reply payload type = %T, want seam.PalaceBackupListResult", outer.Inner)
	}
	if len(result.Sets) != 1 || result.Sets[0].SetID != "set-a" ||
		result.Sets[0].StructureDigest != "91e4d0aa" || !result.Sets[0].LastVerifyOK {
		t.Fatalf("the set summary changed at the boundary: %+v", result.Sets)
	}
}

// A FAILED verification reaches the page as a REPLY with ok=false, its cause and its
// mismatch keys — not as a refusal. The contract's two bad outcomes must stay
// distinguishable on the wire: "the backup failed" and "the backup was taken and is not
// trustworthy", the second being the dangerous one.
func TestPalaceBackupFailedVerifyIsAReplyAndNotARefusal(t *testing.T) {
	first := int64(77)
	service := &recordingPalaceBackup{verify: seam.PalaceBackupVerifyResult{
		SetID: "set-a", Databases: []string{"prime"}, ByteDigest: "3f9a1c2b",
		StructureDigest: "00000000", OK: false, Cause: "backup_artifact_undecodable",
		MismatchKeys: []string{"memories"}, FirstDiffMemory: &first, VerifiedAt: "2026-09-22T04:25:00Z"}}
	post := sendPalaceBackup(t, palaceBackupDeps(t, service), KindQuery, SchemaPalaceBackupVerify,
		map[string]any{"set_id": "set-a"})
	if len(service.verifies) != 1 || service.verifies[0].SetID != "set-a" {
		t.Fatalf("the verify query did not reach the service intact: %+v", service.verifies)
	}
	outer, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("a failed verification was posted as a refusal (%T), not as a result", post.payload)
	}
	result, ok := outer.Inner.(seam.PalaceBackupVerifyResult)
	if !ok {
		t.Fatalf("reply payload type = %T, want seam.PalaceBackupVerifyResult", outer.Inner)
	}
	if result.OK {
		t.Fatal("the failed verification reached the page as ok")
	}
	if result.Cause != "backup_artifact_undecodable" || len(result.MismatchKeys) != 1 ||
		result.FirstDiffMemory == nil || *result.FirstDiffMemory != 77 {
		t.Fatalf("the mismatch detail changed at the boundary: %+v", result)
	}
}

// A nil service refuses every verb with capability-not-wired and never an empty set
// list: an operator reading an empty list as "no backups taken" when the truth is "this
// host cannot back up" would believe a recovery path exists that does not.
func TestPalaceBackupRefusesWhenUnwired(t *testing.T) {
	for _, row := range []struct {
		kind    Kind
		schema  string
		payload map[string]any
	}{
		{KindCommand, SchemaPalaceBackupMutate, map[string]any{"command_id": "bk-1", "action": "backup", "databases": []string{"prime"}}},
		{KindQuery, SchemaPalaceBackupList, map[string]any{}},
		{KindQuery, SchemaPalaceBackupVerify, map[string]any{"set_id": "set-a"}},
	} {
		post := sendPalaceBackup(t, palaceBackupDeps(t, nil), row.kind, row.schema, row.payload)
		payload := recallRefusal(t, post)
		if payload.Code != seam.CodeRouteUnavailable {
			t.Errorf("%s: code = %q, want %q", row.schema, payload.Code, seam.CodeRouteUnavailable)
		}
		if payload.CauseType != seam.RefusalCapabilityNotWired {
			t.Errorf("%s: cause_type = %q, want %q", row.schema,
				payload.CauseType, seam.RefusalCapabilityNotWired)
		}
	}
}

// A backup-leaf refusal keeps ITS code and ITS classification; the boundary composes
// neither.
//
// RE-POINTED AT THE LEAF, ruling 72: "A test fabricating a TypedError on a fake
// service is not coverage; point it at the leaf." This test used to hand the route a
// `recordingPalaceBackup` whose failWith was a TypedError the test itself wrote,
// with a cause token (`backup_set_exists`) that no internal/palace code produces —
// so it asserted only that the ROUTE copies a field, and would have kept passing
// while backup_errors.go set no CauseType at all, which is precisely the defect the
// 2f backup refuter found. It now drives a REAL *palacestore.Store: a verify against
// a set id no stored backup records, which is backupSetNotFoundError. The route is the
// only thing under test either way; what changed is that the error is the leaf's.
func TestPalaceBackupCarriesTheLeafsOwnCauseType(t *testing.T) {
	store, err := palacestore.Open(context.Background(), t.TempDir(), "prime", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	post := sendPalaceBackup(t, palaceBackupDeps(t, store), KindQuery, SchemaPalaceBackupVerify,
		map[string]any{"set_id": "no-such-set"})
	payload := recallRefusal(t, post)
	if payload.Code != seam.CodeRouteUnavailable {
		t.Fatalf("code = %q, want the leaf's own %q", payload.Code, seam.CodeRouteUnavailable)
	}
	// dependency-unavailable, not target-not-found: palace-backup.v1.md's closed
	// cause list puts an absent artifact under `backup_artifact_unreadable`, and
	// internal/palace/backup_error_cause.go records why it follows that rather than
	// minting a set-not-found token.
	if payload.CauseType != seam.RefusalDependencyUnavailable {
		t.Fatalf("cause_type = %q, want the leaf's own %q", payload.CauseType, seam.RefusalDependencyUnavailable)
	}
	if payload.CauseType == "" {
		t.Fatal("the leaf's refusal reached the page unclassified")
	}
}

// The kind split: mutate is a COMMAND and never a query; list and verify are QUERIES and
// never commands. The allowlist enforces it before any route sees the envelope, so a
// query-shaped restore is refused without a route having to guess whether bytes were
// meant to move.
func TestPalaceBackupMutateIsACommandAndTheReadsAreQueries(t *testing.T) {
	if _, registered := schemaTable[KindCommand][SchemaPalaceBackupMutate]; !registered {
		t.Error("the backup mutation is not registered as a command")
	}
	if _, registered := schemaTable[KindQuery][SchemaPalaceBackupMutate]; registered {
		t.Error("the backup mutation is registered as a query; it moves bytes")
	}
	for _, schema := range []string{SchemaPalaceBackupList, SchemaPalaceBackupVerify} {
		if _, registered := schemaTable[KindQuery][schema]; !registered {
			t.Errorf("%s is not registered as a query", schema)
		}
		if _, registered := schemaTable[KindCommand][schema]; registered {
			t.Errorf("%s is registered as a command; it writes nothing", schema)
		}
	}
	service := &recordingPalaceBackup{}
	post := sendPalaceBackup(t, palaceBackupDeps(t, service), KindQuery, SchemaPalaceBackupMutate,
		map[string]any{"command_id": "rs-1", "action": "restore", "set_id": "set-a", "target_dir": "C:/x"})
	if service.calls() != 0 {
		t.Fatalf("a query-shaped restore reached the service %d time(s)", service.calls())
	}
	if _, ok := post.payload.(errorPayload); !ok {
		t.Fatalf("a query-shaped restore was answered rather than refused: %T", post.payload)
	}
}
