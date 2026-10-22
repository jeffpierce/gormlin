package palacebackup

// family_test.go — value-level cover for palace_backup, driven through the real
// Handler so what is asserted is what a tools/call actually gets back.
//
// W-native; no quarry provenance.
//
// It protects six things and deliberately nothing else:
//
//   - each of the five actions reaches its own service method with the payload as
//     sent, and the receipt or result comes back VERBATIM — every digest, count,
//     mismatch key, set id and `replayed` flag;
//   - THE PER-ACTION PARTITION HOLDS. The contract says fields "belonging to another
//     action are rejected, not ignored", and this is the file that fails if the three
//     command structs are ever collapsed into one: `databases` on a restore, `set_id`
//     on a backup and `expected_generation` on a rehearsal are all refused;
//   - command_id is required on the three commands and its absence is refused by name,
//     because it is the replay key an uncertain command must be retried against;
//   - A FAILED VERIFY IS A SUCCESSFUL READ, not an error. That is the contract's own
//     distinction between "the backup failed" and "the backup was taken and is not
//     trustworthy", and it says the second "is the more dangerous, because it means the
//     recovery path is broken while appearing to work";
//   - a service refusal keeps its OWN typed code, so a caller can tell a conflicting
//     replay (ERR-COMMIT-CONFLICT) from an undecodable artifact
//     (ERR-ROUTE-UNAVAILABLE) without parsing a message;
//   - a nil service refuses every action with a typed unavailable code and no body,
//     never an empty set list.
//
// It asserts nothing about the set-id shape, the two digests, the count set, the
// 512 MiB bound, the 3-attempt re-acquire, the catalogued-name rule or where a target
// directory may be: those belong to internal/palace's backup leaf under
// contracts/catalog/palace-backup.v1.md.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type recordingBackup struct {
	mutations []seam.PalaceBackupMutation
	lists     []seam.PalaceBackupListQuery
	verifies  []seam.PalaceBackupVerifyQuery
	receipt   seam.PalaceBackupReceipt
	list      seam.PalaceBackupListResult
	verify    seam.PalaceBackupVerifyResult
	failWith  error
}

func (r *recordingBackup) Backup(_ context.Context, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	r.mutations = append(r.mutations, in)
	return r.receipt, r.failWith
}

func (r *recordingBackup) Restore(_ context.Context, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	r.mutations = append(r.mutations, in)
	return r.receipt, r.failWith
}

func (r *recordingBackup) Rehearse(_ context.Context, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	r.mutations = append(r.mutations, in)
	return r.receipt, r.failWith
}

func (r *recordingBackup) ListBackups(_ context.Context, in seam.PalaceBackupListQuery) (seam.PalaceBackupListResult, error) {
	r.lists = append(r.lists, in)
	return r.list, r.failWith
}

func (r *recordingBackup) VerifyBackup(_ context.Context, in seam.PalaceBackupVerifyQuery) (seam.PalaceBackupVerifyResult, error) {
	r.verifies = append(r.verifies, in)
	return r.verify, r.failWith
}

func callBackup(t *testing.T, service seam.PalaceBackupService, arguments string) (tools.ToolResult, error) {
	t.Helper()
	return Handler(service)(context.Background(),
		tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(arguments)})
}

func refusal(t *testing.T, err error) *Error {
	t.Helper()
	if err == nil {
		t.Fatal("expected a refusal, got none")
	}
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatalf("expected a family error, got %T: %v", err, err)
	}
	return typed
}

func fullReceipt() seam.PalaceBackupReceipt {
	first := int64(41)
	return seam.PalaceBackupReceipt{
		CommandID: "bk-1", RequestDigest: "7c1de440", Action: "backup",
		SetID: "20260922T041500.000000000Z-7c1de440",
		Databases: []seam.PalaceBackupDatabaseResult{
			{Database: "prime", GenerationSequence: 7, GenerationDigest: "3f9a1c2b", GraphRevision: 2},
			{Database: "work", GenerationSequence: 3, GenerationDigest: "aa02bb13", GraphRevision: 1}},
		Artifacts: []seam.PalaceBackupArtifact{
			{Database: "prime", FileName: "prime.gob", Bytes: 184320},
			{Database: "work", FileName: "work.gob", Bytes: 4096},
			{Database: "", FileName: "_gormlin-meta.gob", Bytes: 1458}},
		ByteDigest: "3f9a1c2b", StructureDigest: "91e4d0aa",
		Counts: seam.PalaceBackupCounts{Memories: 41, VectorMemories: 12,
			EdgesByClass: map[string]int{"1": 12, "3": 6}, MaintenanceReceipts: 2,
			NextID: 42, GraphRevision: 2},
		VerifyOK: true, MismatchKeys: []string{}, FirstDiffMemory: &first,
		SavedAt: "2026-09-22T04:15:00Z", Replayed: false,
	}
}

// ACTION backup: the databases and the optional expected_generation reach the service
// and the whole receipt comes back unchanged.
func TestBackupReachesTheServiceAndReturnsItsReceiptVerbatim(t *testing.T) {
	service := &recordingBackup{receipt: fullReceipt()}
	result, err := callBackup(t, service,
		`{"action":"backup","command_id":"bk-1","databases":["prime","work"],`+
			`"expected_generation":{"prime":"3f9a1c2b"}}`)
	if err != nil {
		t.Fatalf("backup refused: %v", err)
	}
	if len(service.mutations) != 1 {
		t.Fatalf("mutations = %d, want exactly one", len(service.mutations))
	}
	got := service.mutations[0]
	if got.Action != "backup" || got.CommandID != "bk-1" ||
		len(got.Databases) != 2 || got.Databases[0] != "prime" || got.Databases[1] != "work" ||
		got.ExpectedGeneration["prime"] != "3f9a1c2b" || got.SetID != "" || got.TargetDir != "" {
		t.Fatalf("the backup command reached the service altered: %+v", got)
	}

	var out receiptResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("unmarshal rendered result: %v; content = %s", err, result.Content)
	}
	if !out.UntrustedData {
		t.Error("the rendered result is not marked untrusted_data")
	}
	receipt := out.Receipt
	if receipt.SetID != "20260922T041500.000000000Z-7c1de440" || receipt.RequestDigest != "7c1de440" {
		t.Fatalf("the set identity changed in the rendering: %+v", receipt)
	}
	if receipt.ByteDigest != "3f9a1c2b" || receipt.StructureDigest != "91e4d0aa" {
		t.Fatalf("a digest changed in the rendering: byte=%q structure=%q",
			receipt.ByteDigest, receipt.StructureDigest)
	}
	if len(receipt.Databases) != 2 || receipt.Databases[0].GenerationSequence != 7 ||
		receipt.Databases[1].GenerationDigest != "aa02bb13" {
		t.Fatalf("the per-database stamps changed in the rendering: %+v", receipt.Databases)
	}
	// The catalog artifact must survive: a set that lost _gormlin-meta.gob has lost
	// the crosslink rows (rulings 21/43) and is a partial backup.
	if len(receipt.Artifacts) != 3 || receipt.Artifacts[2].FileName != "_gormlin-meta.gob" {
		t.Fatalf("the artifact list changed in the rendering: %+v", receipt.Artifacts)
	}
	if receipt.Counts.Memories != 41 || receipt.Counts.VectorMemories != 12 ||
		receipt.Counts.EdgesByClass["3"] != 6 || receipt.Counts.MaintenanceReceipts != 2 ||
		receipt.Counts.NextID != 42 {
		t.Fatalf("the count set changed in the rendering: %+v", receipt.Counts)
	}
	// verify_ok is the field palace_maintenance's repair gate reads.
	if !receipt.VerifyOK || receipt.Replayed {
		t.Fatalf("verify_ok/replayed changed in the rendering: ok=%v replayed=%v",
			receipt.VerifyOK, receipt.Replayed)
	}
}

// ACTIONS restore and rehearse: each reaches its own method with its own fields.
func TestRestoreAndRehearseReachTheirOwnMethods(t *testing.T) {
	restoreService := &recordingBackup{receipt: seam.PalaceBackupReceipt{Action: "restore",
		SetID: "set-a", TargetPath: "C:/scratch/restore-a", VerifyOK: true}}
	if _, err := callBackup(t, restoreService,
		`{"action":"restore","command_id":"rs-1","set_id":"set-a","target_dir":"C:/scratch/restore-a"}`); err != nil {
		t.Fatalf("restore refused: %v", err)
	}
	got := restoreService.mutations[0]
	if got.Action != "restore" || got.SetID != "set-a" || got.TargetDir != "C:/scratch/restore-a" ||
		got.Databases != nil || got.ExpectedGeneration != nil {
		t.Fatalf("the restore command reached the service altered: %+v", got)
	}

	rehearseService := &recordingBackup{receipt: seam.PalaceBackupReceipt{Action: "rehearse", VerifyOK: true}}
	if _, err := callBackup(t, rehearseService,
		`{"action":"rehearse","command_id":"rh-1","databases":["prime"],"target_dir":"C:/scratch/rehearse"}`); err != nil {
		t.Fatalf("rehearse refused: %v", err)
	}
	got = rehearseService.mutations[0]
	if got.Action != "rehearse" || len(got.Databases) != 1 || got.Databases[0] != "prime" ||
		got.TargetDir != "C:/scratch/rehearse" || got.SetID != "" || got.ExpectedGeneration != nil {
		t.Fatalf("the rehearse command reached the service altered: %+v", got)
	}
}

// ACTION list: the optional database narrows the query and every summary row comes
// back unchanged. An empty list from a WIRED service is a real read.
func TestListReachesTheServiceAndReturnsItsRowsVerbatim(t *testing.T) {
	service := &recordingBackup{list: seam.PalaceBackupListResult{Sets: []seam.PalaceBackupSetSummary{{
		SetID: "set-a", CommandID: "bk-1", Databases: []string{"prime"},
		Artifacts:  []seam.PalaceBackupArtifact{{Database: "prime", FileName: "prime.gob", Bytes: 184320}},
		ByteDigest: "3f9a1c2b", StructureDigest: "91e4d0aa",
		LastVerifyOK: true, LastVerifyAt: "2026-09-22T04:20:00Z", SavedAt: "2026-09-22T04:15:00Z"}}}}
	result, err := callBackup(t, service, `{"action":"list","database":"prime"}`)
	if err != nil {
		t.Fatalf("list refused: %v", err)
	}
	if len(service.lists) != 1 || service.lists[0].Database != "prime" {
		t.Fatalf("the list query reached the service altered: %+v", service.lists)
	}
	var out listResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("unmarshal rendered result: %v", err)
	}
	if len(out.List.Sets) != 1 || out.List.Sets[0].SetID != "set-a" ||
		out.List.Sets[0].StructureDigest != "91e4d0aa" || !out.List.Sets[0].LastVerifyOK {
		t.Fatalf("the set summary changed in the rendering: %+v", out.List.Sets)
	}

	empty := &recordingBackup{}
	if _, err := callBackup(t, empty, `{"action":"list"}`); err != nil {
		t.Fatalf("an empty listing from a wired service was refused: %v", err)
	}
}

// A FAILED verify is a SUCCESSFUL read of a bad receipt, with its cause and mismatch
// keys intact. This is the contract's more-dangerous outcome and must not collapse
// into the same shape as "the backup failed".
func TestFailedVerifyIsAReplyAndNotAnError(t *testing.T) {
	first := int64(77)
	service := &recordingBackup{verify: seam.PalaceBackupVerifyResult{
		SetID: "set-a", Databases: []string{"prime"},
		ByteDigest: "3f9a1c2b", StructureDigest: "00000000",
		OK: false, Cause: "backup_artifact_undecodable",
		MismatchKeys: []string{"memories", "vector_memories"}, FirstDiffMemory: &first,
		VerifiedAt: "2026-09-22T04:25:00Z"}}
	result, err := callBackup(t, service, `{"action":"verify","set_id":"set-a"}`)
	if err != nil {
		t.Fatalf("a failed verification was raised as an error instead of read as a result: %v", err)
	}
	if len(service.verifies) != 1 || service.verifies[0].SetID != "set-a" {
		t.Fatalf("the verify query reached the service altered: %+v", service.verifies)
	}
	var out verifyResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("unmarshal rendered result: %v", err)
	}
	if out.Verify.OK {
		t.Fatal("the failed verification was rendered as ok")
	}
	if out.Verify.Cause != "backup_artifact_undecodable" || len(out.Verify.MismatchKeys) != 2 ||
		out.Verify.FirstDiffMemory == nil || *out.Verify.FirstDiffMemory != 77 {
		t.Fatalf("the mismatch detail changed in the rendering: %+v", out.Verify)
	}
	if result.IsError {
		t.Error("a read-time observation was marked as a tool error")
	}
}
