package providerhost

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialsource"
)

func TestCodexLoginRecordRetriesIdenticalObservationAfterSaveFailure(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "blocked")
	if err := os.WriteFile(blocker, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	r := &codexLoginRecords{path: filepath.Join(blocker, "records.json"), log: slog.New(slog.NewTextHandler(io.Discard, nil)), data: codexLoginFile{Version: 1, Sources: map[string]codexLoginEntry{}}, observed: map[string]bool{}}
	obs := credentialsource.CodexLoginObservation{SourceID: "source", AccountID: "account", SignInHome: "fixture", State: credentialsource.CodexSignInChatGPT, LoginFP: "fixture-fingerprint", At: time.Now()}
	if _, err := r.ObserveCodexLogin(obs); err == nil || !r.dirty {
		t.Fatal("failed save reported durable")
	}
	if _, err := r.ObserveCodexLogin(obs); err == nil {
		t.Fatal("unchanged observation skipped failed save")
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ObserveCodexLogin(obs); err != nil || r.dirty {
		t.Fatal("identical observation did not recover persistence")
	}
	if _, err := os.ReadFile(r.path); err != nil {
		t.Fatal("recovered record absent")
	}
}
