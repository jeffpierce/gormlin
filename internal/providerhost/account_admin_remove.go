package providerhost

import (
	"context"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// removedSource is what a Remove must do, after it commits, for one credential
// source only the removed account read: retire the source row, unlink this
// profile's stored key reference, and erase (or, for the Codex CLI's own home, keep and say
// so) the Codex sign-in folder that holds the account's ChatGPT login.
type removedSource struct {
	sourceID    string
	accountID   string
	eraseSIWC   bool
	erasePasted bool
	signInHome  string
	keptSignIn  string
}

// removedSourceEffects decides those effects against the graph after removal.
// A sign-in folder another remaining account still reads is left alone.
func (a *AccountAdmin) removedSourceEffects(ctx context.Context, before config.Snapshot, after config.ProviderState, sourceIDs []string) ([]removedSource, error) {
	if len(sourceIDs) == 0 {
		return nil, nil
	}
	summaries, err := a.resources.Credentials.ReadSourceSummaries(ctx)
	if err != nil {
		return nil, accountError(seam.CodeCredentialUnavailable, "account_source_lookup_unavailable")
	}
	byID := make(map[string]credentialauthority.SourceSummary, len(summaries))
	for _, summary := range summaries {
		byID[summary.SourceID] = summary
	}
	remaining := before
	remaining.Config.Providers = &after
	held := heldSummaries(summaries, currentSourceHolders(remaining))
	out := []removedSource{}
	seen := map[string]bool{}
	for _, id := range sourceIDs {
		summary, ok := byID[id]
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		direct := summary.Kind == credentialsource.OpenAISubscriptionSource
		item := removedSource{sourceID: id, accountID: summary.AccountID, eraseSIWC: direct,
			erasePasted: !direct && summary.Class == credentialauthority.SourceClassPastedKey}
		if summary.Kind == credentialauthority.KindCodexVendorObserver && summary.Class == credentialauthority.SourceClassSignInFile && filepath.IsAbs(summary.Path) {
			home := filepath.Dir(summary.Path)
			switch {
			case signInStillRead(held, home):
			case gormlinCodexHome(before.Config.DataRoot, home) && !sameSourcePath(home, before.Config.CodexHome):
				item.signInHome = home
			default:
				item.keptSignIn = home
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// gormlinCodexHome reports whether home is one of the per-account sign-in
// folders Gormlin itself created: exactly one level under the data root's
// codex-signin folder (codex_signin_home.go). Nothing else is ever erased.
func gormlinCodexHome(dataRoot, home string) bool {
	if dataRoot == "" || !filepath.IsAbs(dataRoot) || !filepath.IsAbs(home) {
		return false
	}
	name := filepath.Base(home)
	return codexHomeSegment.MatchString(name) && name != "." && name != ".." &&
		sameSourcePath(filepath.Dir(home), filepath.Join(dataRoot, codexSignInDirectory))
}

func signInStillRead(held []credentialauthority.SourceSummary, home string) bool {
	for _, summary := range held {
		if summary.Class == credentialauthority.SourceClassSignInFile && summary.Path != "" && sameSourcePath(filepath.Dir(summary.Path), home) {
			return true
		}
	}
	return false
}
