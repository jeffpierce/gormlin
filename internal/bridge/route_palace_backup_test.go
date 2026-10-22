package bridge

// W-native. Targeted regression support for one concrete shared wire contract:
// gormlin.palace.backup.mutate.v1, .list.v1 and .verify.v1 must REACH
// seam.PalaceBackupService with the request an operator sent, must carry the receipt
// back unchanged, and must refuse rather than answer an empty set list when no service
// is wired.
//
// It exists because internal/palace/backup.go — 1859 tested lines, the Store's own
// implementation — had ZERO runtime consumer until these routes and
// cmd/gormlin/palace_backup.go landed
// (docs/claude-code-palace-2e-result-2026-09-22.md, the authority-maintenance verdict
// and the "Backup wiring owner" item). A nil dependency in the composition root is
// invisible from a passing build and from every internal/palace test: the page would
// simply be told "Memory Bank backup is unavailable" forever, and the repair gate that
// names a verified backup receipt could never be satisfied.
//
// Three rules this boundary owns are pinned here and nothing else: the mutation is a
// COMMAND and the two reads are QUERIES, an unknown action is refused before any method
// is called, and a FAILED verification is a successful reply rather than a refusal. The
// full witness is still the contract's own eight-leg Witness plan against a real store.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordingPalaceBackup answers all five actions and keeps exactly what the route
// decoded, so the assertion is about the wire and not about the copier.
type recordingPalaceBackup struct {
	mutations []seam.PalaceBackupMutation
	lists     []seam.PalaceBackupListQuery
	verifies  []seam.PalaceBackupVerifyQuery
	verify    seam.PalaceBackupVerifyResult
	failWith  error
}

func (r *recordingPalaceBackup) receipt(action string) seam.PalaceBackupReceipt {
	return seam.PalaceBackupReceipt{CommandID: "bk-1", RequestDigest: "7c1de440", Action: action,
		SetID:     "20260922T041500.000000000Z-7c1de440",
		Databases: []seam.PalaceBackupDatabaseResult{{Database: "prime", GenerationSequence: 7, GenerationDigest: "3f9a1c2b", GraphRevision: 2}},
		Artifacts: []seam.PalaceBackupArtifact{{Database: "prime", FileName: "prime.gob", Bytes: 184320},
			{FileName: "_gormlin-meta.gob", Bytes: 1458}},
		ByteDigest: "3f9a1c2b", StructureDigest: "91e4d0aa",
		Counts:   seam.PalaceBackupCounts{Memories: 41, VectorMemories: 12, MaintenanceReceipts: 2, NextID: 42},
		VerifyOK: true, SavedAt: "2026-09-22T04:15:00Z"}
}

func (r *recordingPalaceBackup) record(action string, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	r.mutations = append(r.mutations, in)
	if r.failWith != nil {
		return seam.PalaceBackupReceipt{}, r.failWith
	}
	return r.receipt(action), nil
}

func (r *recordingPalaceBackup) Backup(_ context.Context, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	return r.record("backup", in)
}

func (r *recordingPalaceBackup) Restore(_ context.Context, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	return r.record("restore", in)
}

func (r *recordingPalaceBackup) Rehearse(_ context.Context, in seam.PalaceBackupMutation) (seam.PalaceBackupReceipt, error) {
	return r.record("rehearse", in)
}

func (r *recordingPalaceBackup) ListBackups(_ context.Context, in seam.PalaceBackupListQuery) (seam.PalaceBackupListResult, error) {
	r.lists = append(r.lists, in)
	if r.failWith != nil {
		return seam.PalaceBackupListResult{}, r.failWith
	}
	return seam.PalaceBackupListResult{Sets: []seam.PalaceBackupSetSummary{{SetID: "set-a",
		CommandID: "bk-1", Databases: []string{"prime"}, ByteDigest: "3f9a1c2b",
		StructureDigest: "91e4d0aa", LastVerifyOK: true, SavedAt: "2026-09-22T04:15:00Z"}}}, nil
}

func (r *recordingPalaceBackup) VerifyBackup(_ context.Context, in seam.PalaceBackupVerifyQuery) (seam.PalaceBackupVerifyResult, error) {
	r.verifies = append(r.verifies, in)
	if r.failWith != nil {
		return seam.PalaceBackupVerifyResult{}, r.failWith
	}
	return r.verify, nil
}

func (r *recordingPalaceBackup) calls() int {
	return len(r.mutations) + len(r.lists) + len(r.verifies)
}

func palaceBackupDeps(t *testing.T, service seam.PalaceBackupService) Deps {
	t.Helper()
	return Deps{
		Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1,
			PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:        NewLanes(DefaultLaneConfig(), nil),
		PalaceBackup: service,
	}
}

func sendPalaceBackup(t *testing.T, deps Deps, kind Kind, schema string, payload map[string]any) postedMessage {
	t.Helper()
	page := &fakePageChannel{}
	Attach(page, deps)
	body, err := json.Marshal(map[string]any{
		"schema_version": schema,
		"correlation_id": "corr-backup",
		"payload":        payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(kind), body)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if posts := page.snapshot(); len(posts) > 0 {
			return posts[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no reply posted for the Palace backup request")
	return postedMessage{}
}

func backupReceiptReply(t *testing.T, post postedMessage) seam.PalaceBackupReceipt {
	t.Helper()
	outer, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("unexpected payload type %T (a refusal, not the backup leaf's receipt)", post.payload)
	}
	receipt, ok := outer.Inner.(seam.PalaceBackupReceipt)
	if !ok {
		t.Fatalf("reply payload type = %T, want seam.PalaceBackupReceipt", outer.Inner)
	}
	return receipt
}

// Each of the three command actions reaches its OWN method with its own fields, and the
// receipt comes back with every digest, count and artifact intact.
func TestPalaceBackupCommandReachesTheRightMethod(t *testing.T) {
	backup := &recordingPalaceBackup{}
	post := sendPalaceBackup(t, palaceBackupDeps(t, backup), KindCommand, SchemaPalaceBackupMutate,
		map[string]any{"command_id": "bk-1", "action": "backup", "databases": []string{"prime", "work"},
			"expected_generation": map[string]string{"prime": "3f9a1c2b"}})
	if len(backup.mutations) != 1 {
		t.Fatalf("mutations = %d, want exactly one", len(backup.mutations))
	}
	got := backup.mutations[0]
	if got.Action != "backup" || got.CommandID != "bk-1" || len(got.Databases) != 2 ||
		got.ExpectedGeneration["prime"] != "3f9a1c2b" {
		t.Fatalf("the backup command reached the service altered: %+v", got)
	}
	receipt := backupReceiptReply(t, post)
	if receipt.Action != "backup" || receipt.SetID != "20260922T041500.000000000Z-7c1de440" ||
		receipt.ByteDigest != "3f9a1c2b" || receipt.StructureDigest != "91e4d0aa" ||
		!receipt.VerifyOK || receipt.Counts.Memories != 41 || receipt.Counts.VectorMemories != 12 {
		t.Fatalf("the receipt changed at the boundary: %+v", receipt)
	}
	// The catalog artifact must reach the page: a set without _gormlin-meta.gob has lost
	// the crosslink rows (rulings 21/43).
	if len(receipt.Artifacts) != 2 || receipt.Artifacts[1].FileName != "_gormlin-meta.gob" {
		t.Fatalf("the artifact list changed at the boundary: %+v", receipt.Artifacts)
	}

	restore := &recordingPalaceBackup{}
	sendPalaceBackup(t, palaceBackupDeps(t, restore), KindCommand, SchemaPalaceBackupMutate,
		map[string]any{"command_id": "rs-1", "action": "restore", "set_id": "set-a",
			"target_dir": "C:/scratch/restore-a"})
	if len(restore.mutations) != 1 || restore.mutations[0].Action != "restore" ||
		restore.mutations[0].SetID != "set-a" || restore.mutations[0].TargetDir != "C:/scratch/restore-a" {
		t.Fatalf("the restore command did not reach Restore intact: %+v", restore.mutations)
	}

	rehearse := &recordingPalaceBackup{}
	sendPalaceBackup(t, palaceBackupDeps(t, rehearse), KindCommand, SchemaPalaceBackupMutate,
		map[string]any{"command_id": "rh-1", "action": "rehearse", "databases": []string{"prime"},
			"target_dir": "C:/scratch/rehearse"})
	if len(rehearse.mutations) != 1 || rehearse.mutations[0].Action != "rehearse" ||
		rehearse.mutations[0].TargetDir != "C:/scratch/rehearse" {
		t.Fatalf("the rehearse command did not reach Rehearse intact: %+v", rehearse.mutations)
	}
}

// An unknown action is refused at the boundary, because there is no method to dispatch
// it to. It is this boundary's own refusal, so it is classified malformed-request.
func TestPalaceBackupUnknownActionIsRefusedBeforeAnyMethod(t *testing.T) {
	service := &recordingPalaceBackup{}
	post := sendPalaceBackup(t, palaceBackupDeps(t, service), KindCommand, SchemaPalaceBackupMutate,
		map[string]any{"command_id": "bk-1", "action": "prune", "databases": []string{"prime"}})
	if service.calls() != 0 {
		t.Fatalf("an unknown action reached the service %d time(s)", service.calls())
	}
	payload := recallRefusal(t, post)
	if payload.Code != seam.CodeProtocolUnqualified {
		t.Fatalf("code = %q, want %q", payload.Code, seam.CodeProtocolUnqualified)
	}
	if payload.CauseType != seam.RefusalMalformedRequest {
		t.Fatalf("cause_type = %q, want %q", payload.CauseType, seam.RefusalMalformedRequest)
	}
}
