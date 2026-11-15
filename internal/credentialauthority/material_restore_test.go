package credentialauthority

import (
	"context"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
)

func TestCapturedKeyRollbackKeepsPriorAndRejectsConcurrentReplacement(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("requires isolated platform store harness outside Windows")
	}
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewProtectedMaterialStore(h)
	ctx := context.Background()
	if err := s.PutAPIKey(ctx, "fixture-source", "fixture-account", "fixture-provider", "fixture-route", []byte("fixture-old")); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.CaptureAPIKey(ctx, "fixture-source")
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Wipe()
	if err := s.PutAPIKeyForActivation(ctx, &snapshot, "fixture-account", "fixture-provider", "fixture-route", []byte("fixture-next")); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreAPIKey(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReadAPIKey(ctx, "fixture-source", "fixture-account", "fixture-provider", "fixture-route")
	if err != nil || string(got) != "fixture-old" {
		t.Fatal("rollback did not recover exact prior key")
	}
	if err := s.PutAPIKey(ctx, "fixture-source", "fixture-account", "fixture-provider", "fixture-route", []byte("fixture-later")); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreAPIKey(ctx, snapshot); err == nil {
		t.Fatal("rollback overwrote a later explicit replacement")
	}
}
