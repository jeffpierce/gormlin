package main

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/onboardinglocal"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEmbeddingSetupLifecycleAdmission(t *testing.T) {
	ctx := context.Background()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := jobfiles.New(files, nil)
	owner := onboardinglocal.New(ctx, nil, nil)
	t.Cleanup(owner.Close)
	if err := owner.SetSetupJobStore(store); err != nil {
		t.Fatal(err)
	}
	owner.SetEmbeddingSetupConfig(func(context.Context) (uint64, string, string, error) {
		return 0, "", "", errors.New("embedding configuration withheld by this test")
	})
	consent := seam.LocalModelSetupConsent{Action: "pull"}
	check := func(want string) {
		t.Helper()
		_, err := owner.StartEmbeddingSetupForPrincipal(ctx, "principal", "command", consent)
		var cause *onboardinglocal.Error
		if !errors.As(err, &cause) || cause.Cause != want {
			t.Fatalf("want %s, got %v", want, err)
		}
	}
	check("setup_storage_unavailable")
	svc := joblifecycle.New(store, nil)
	if err := enableEmbeddingSetupJobs(svc, owner, store); err != nil {
		t.Fatal(err)
	}
	// Past the storage gate, the withheld configuration stops the start before any process or network effect.
	check("config_unavailable")
}

func TestEmbeddingSetupLifecycleRegistrationFailureStaysDisabled(t *testing.T) {
	ctx := context.Background()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := jobfiles.New(files, nil)
	owner := onboardinglocal.New(ctx, nil, nil)
	t.Cleanup(owner.Close)
	if err := owner.SetSetupJobStore(store); err != nil {
		t.Fatal(err)
	}
	svc := joblifecycle.New(store, nil)
	if err := svc.Register(onboardinglocal.SetupJobKind, joblifecycle.Uncached{}); err != nil {
		t.Fatal(err)
	}
	if err := enableEmbeddingSetupJobs(svc, owner, store); err == nil {
		t.Fatal("duplicate owner accepted")
	}
	consent := seam.LocalModelSetupConsent{Action: "pull"}
	_, err = owner.StartEmbeddingSetupForPrincipal(ctx, "principal", "command", consent)
	var cause *onboardinglocal.Error
	if !errors.As(err, &cause) || cause.Cause != "setup_storage_unavailable" {
		t.Fatalf("registration failure enabled admission: %v", err)
	}
}
