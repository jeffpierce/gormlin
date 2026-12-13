package credentialauthority_test

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// FileLocators names every saved sign-in file an observer reads, from the
// enrolled sources and not from config, and reads none of them: the files
// named here do not even exist.
func TestFileLocatorsListsEveryEnrolledSignInFileWithoutReadingIt(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	a, err := credentialauthority.New(credentialauthority.Options{Homes: h, Logger: slog.New(slog.DiscardHandler),
		ConfigValidator: func(context.Context, credentialauthority.ConfigValidationRequest) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	elsewhere := t.TempDir()
	codexAuth, claudeAuth := filepath.Join(elsewhere, "codex", "auth.json"), filepath.Join(elsewhere, "claude", ".credentials.json")
	revision := seam.ConfigRevisionInt(1)
	for i, src := range []struct {
		kind    string
		locator credentialauthority.Locator
	}{
		{credentialsource.CodexVendorObserver, credentialauthority.Locator{Kind: "file", Path: codexAuth}},
		{credentialsource.AnthropicVendorObserver, credentialauthority.Locator{Kind: "file", Path: claudeAuth}},
		{credentialsource.OpenAIProtectedAPIKeySource, credentialauthority.Locator{Kind: "protected_material", Path: "src-key"}},
	} {
		id := []string{"src-codex", "src-claude", "src-key"}[i]
		if _, err := a.EnrollSource(ctx, credentialauthority.EnrollSourceRequest{CommandID: "enroll-" + id, ConfigRevision: revision,
			SourceID: id, AccountID: "acct-" + id, Kind: src.kind, Ownership: credentialauthority.OwnershipVendorObserver,
			Locator: src.locator}); err != nil {
			t.Fatalf("enroll %s: %v", id, err)
		}
	}
	got, err := a.FileLocators(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	want := []string{claudeAuth, codexAuth}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("file locators = %v, want %v", got, want)
	}
}
