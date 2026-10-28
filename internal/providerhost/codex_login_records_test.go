package providerhost

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialsource"
)

// A record left by a source that is no longer configured shares the live
// source's login fingerprint; it was reported as a second account using the
// same ChatGPT login on every boot (witness 2026-10-27, other_source_id
// ef504337…). Only a source observed by this process counts.
func TestCodexLoginSharedOnlyWithObservedSources(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, codexSignInDirectory, codexLoginRecordsFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	ghost := `{"version":1,"sources":{"ghost":{"account_id":"old","state":"chatgpt","login_fp":"fp1","observed_at":"2026-10-01T00:00:00Z"}}}`
	if err := os.WriteFile(path, []byte(ghost), 0o600); err != nil {
		t.Fatal(err)
	}
	records := openCodexLoginRecords(root, slog.Default())
	observe := func(source string) credentialsource.CodexLoginRecord {
		record, err := records.ObserveCodexLogin(credentialsource.CodexLoginObservation{SourceID: source, AccountID: "a",
			State: credentialsource.CodexSignInChatGPT, LoginFP: "fp1", At: time.Now().UTC()})
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	if first := observe("live-1"); len(first.SharedWith) != 0 {
		t.Fatalf("live-1 shares with %v; the ghost record is not a configured source", first.SharedWith)
	}
	if second := observe("live-2"); len(second.SharedWith) != 1 || second.SharedWith[0] != "live-1" {
		t.Fatalf("live-2 shares with %v, want [live-1]", second.SharedWith)
	}
}
