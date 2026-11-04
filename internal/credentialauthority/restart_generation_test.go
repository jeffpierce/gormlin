package credentialauthority_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Witnessed 2026-11-03 (sbw-1.run2): an OpenAI-compatible host key that
// published in the session it was connected in never published after a
// restart. Generations are in-process, so every launch loads the reference
// as "registered" with none, and the activation metadata read refused the
// route (metadata_generation_unavailable) before the activation's own
// preparation could resolve it and mint one. Every protected API key kind
// shares the path; compat is the one that was witnessed.
func TestProtectedKeyRoutePreparesAfterRestart(t *testing.T) {
	for _, tc := range []struct{ provider, kind, route, class string }{
		{"openai-compat", credentialsource.OpenAICompatProtectedAPIKeySource, "RT-OPENAI-COMPAT-HTTP", "openai-compat-api-key"},
		{"openai", credentialsource.OpenAIProtectedAPIKeySource, "RT-OPENAI-API-HTTP", "openai-api-key"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			target := credentialauthority.ResolveTarget{ReferenceID: "ref-1", SourceID: "src-1", AccountID: "acct-1",
				RouteInstanceID: "route-1", RouteTypeID: tc.route, Mode: seam.ExecutionModeOrdinary, ExpectedCredentialClass: tc.class}
			open := func() (*credentialauthority.Authority, *credentialauthority.ProtectedMaterialStore) {
				h, err := homes.Open(root, slog.New(slog.DiscardHandler))
				if err != nil {
					t.Fatal(err)
				}
				material := credentialauthority.NewProtectedMaterialStore(h)
				a, err := credentialauthority.New(credentialauthority.Options{Homes: h, Logger: slog.New(slog.DiscardHandler),
					ConfigValidator: func(context.Context, credentialauthority.ConfigValidationRequest) error { return nil },
					Adapters: []credentialauthority.SourceAdapter{&credentialsource.ProtectedAPIKeyObserver{
						Logger: slog.New(slog.DiscardHandler), Reader: material, Provider: tc.provider, Route: tc.route, KindID: tc.kind}}})
				if err != nil {
					t.Fatal(err)
				}
				return a, material
			}

			// The connect session: store the key, enroll and resolve it.
			first, material := open()
			if err := material.PutAPIKeyForEnrollment(ctx, target.SourceID, target.AccountID, tc.provider, tc.route, []byte("placeholder-key")); err != nil {
				t.Fatal(err)
			}
			revision := seam.ConfigRevisionInt(4)
			connect := credentialauthority.ActivationPlan{ConfigRevision: revision, Target: target,
				Enroll: &credentialauthority.EnrollSourceRequest{CommandID: "enroll", ConfigRevision: revision, SourceID: target.SourceID,
					AccountID: target.AccountID, Kind: tc.kind, Ownership: credentialauthority.OwnershipVendorObserver,
					Locator: credentialauthority.Locator{Kind: "protected_material", Path: target.SourceID}},
				Register: &credentialauthority.RegisterReferenceRequest{CommandID: "register", ConfigRevision: revision,
					ReferenceID: target.ReferenceID, AccountID: target.AccountID, SourceID: target.SourceID, Enabled: true,
					Grants: []seam.CredentialGrant{{RouteInstanceID: target.RouteInstanceID, RouteTypeID: tc.route,
						Mode: target.Mode, ExpectedCredentialClass: tc.class}}}}
			if generation := resolveOnce(t, first, connect); generation != 1 {
				t.Fatalf("connect session minted generation %d, want 1", generation)
			}
			if row := first.ReadActivationMetadataEach(ctx, []credentialauthority.ResolveTarget{target})[0]; row.Err != nil {
				t.Fatalf("connect session metadata unavailable: %v", row.Err)
			}
			_ = first.Close()

			// The restart: a new authority over the same data root.
			second, _ := open()
			row := second.ReadActivationMetadataEach(ctx, []credentialauthority.ResolveTarget{target})[0]
			if row.Err != nil {
				t.Fatalf("after restart the activation metadata read refused the route: cause=%s err=%v", causeOf(row.Err), row.Err)
			}
			if row.Metadata.Target.ExpectedGeneration != nil {
				t.Fatalf("after restart metadata reported generation %d before any resolve", *row.Metadata.Target.ExpectedGeneration)
			}
			// The activation's own preparation resolves once and mints this launch's first generation.
			if generation := resolveOnce(t, second, credentialauthority.ActivationPlan{ConfigRevision: seam.ConfigRevisionInt(5), Target: row.Metadata.Target}); generation != 1 {
				t.Fatalf("restart resolve minted generation %d, want 1", generation)
			}
			// The generation fence is back for every later read.
			after := second.ReadActivationMetadataEach(ctx, []credentialauthority.ResolveTarget{target})[0]
			if after.Err != nil || after.Metadata.Target.ExpectedGeneration == nil || *after.Metadata.Target.ExpectedGeneration != 1 {
				t.Fatalf("after the restart resolve metadata = %+v err=%v, want generation 1", after.Metadata.Target, after.Err)
			}
		})
	}
}

func resolveOnce(t *testing.T, a *credentialauthority.Authority, plan credentialauthority.ActivationPlan) int64 {
	t.Helper()
	prepared, err := a.PrepareActivation(context.Background(), plan)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	receipt, err := a.ApplyPrepared(context.Background(), prepared)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if receipt.Generation == nil {
		t.Fatal("apply recorded no generation")
	}
	return *receipt.Generation
}

func causeOf(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.UnderlyingCause.Type
	}
	return "untyped"
}
