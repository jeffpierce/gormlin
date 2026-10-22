package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// restoreKeepsDataRoot refuses a backup whose saved settings keep this
// profile's data in another folder than the ledger it would replace. A copy
// taken before a profile was moved or adopted still names the old folder;
// activating it would point transcripts, memory and logs back there.
func restoreKeepsDataRoot(ctx context.Context, ledgerPath, backupPath, profileRoot string) error {
	backupRoot, ok := durableDataRoot(ctx, backupPath)
	if !ok {
		// No settings snapshot to compare (an older schema or an unreadable
		// authority); the identity, schema and integrity checks still apply.
		return nil
	}
	want := profileRoot
	if current, ok := durableDataRoot(ctx, ledgerPath); ok {
		want = current
	}
	if want == "" || sameTranscriptPath(backupRoot, want) {
		return nil
	}
	return &ledger.RestoreRefusal{Check: "data_root", Detail: fmt.Sprintf(
		"the backup's settings keep this profile's data in %q, but this profile's data lives in %q; restoring it would point Gormlin at the other folder, so it was not restored",
		backupRoot, want)}
}

// durableDataRoot reads only DataRoot from a ledger's active configuration
// snapshot (read-only; the snapshot itself is never logged).
func durableDataRoot(ctx context.Context, path string) (string, bool) {
	snapshot, recognized, err := ledger.ReadProfileConfigSnapshot(ctx, path)
	if err != nil || !recognized {
		return "", false
	}
	var settings struct{ DataRoot string }
	if json.Unmarshal(snapshot.SnapshotJSON, &settings) != nil || settings.DataRoot == "" {
		return "", false
	}
	return settings.DataRoot, true
}
