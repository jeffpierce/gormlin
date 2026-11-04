package providerhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// codexSignInDirectory is the data-root folder holding one Codex sign-in home
// per Gormlin Codex account after the first.
const codexSignInDirectory = "codex-signin"

var codexHomeSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// codexSignInLocator chooses the sign-in file one new Codex account reads.
//
// Jeff's per-account Codex ruling (JEFF-RULINGS-2026-09-24, gormlin:776) gives
// every Codex account its own sign-in, so a home ChatGPT subscription and a
// work one never bill through one login. The first Codex account keeps reading
// the Codex CLI's own home (config codex_home, ~/.codex by default) - where the
// operator already signed in, and the open question of record says to keep it
// there. Every further Codex account gets its own home under the data root;
// the operator signs in to it from Admin (Sign in on the account), which runs
// `codex login` with CODEX_HOME set to that home. Token refresh already runs
// in the directory of the selected file, so it follows the account too.
//
// It returns the absolute auth.json path and the closed reason it was chosen.
func codexSignInLocator(ctx context.Context, credentials *credentialauthority.Authority, snapshot config.Snapshot, accountID string, log *slog.Logger) (string, string, error) {
	shared := filepath.Join(snapshot.Config.CodexHome, "auth.json")
	if credentials == nil {
		return "", "", enrollmentError(seam.CodeRouteUnavailable, "enrollment_source_lookup_unavailable")
	}
	summaries, err := credentials.ReadSourceSummaries(ctx)
	if err != nil {
		return "", "", enrollmentError(seam.CodeCredentialUnavailable, "enrollment_source_lookup_unavailable")
	}
	// Only an account the saved graph still holds takes the CLI home: once the
	// first Codex account is removed, the next one reads the CLI home again.
	sharedTaken := ""
	for _, existing := range heldSummaries(summaries, currentSourceHolders(snapshot)) {
		if existing.Kind == credentialauthority.KindCodexVendorObserver && sameSourcePath(existing.Path, shared) {
			sharedTaken = existing.AccountID
			break
		}
	}
	if sharedTaken == "" {
		log.Info("codex sign-in home selected", "module", "config", "account_id", accountID,
			"sign_in_home", filepath.Dir(shared), "reason", "codex_cli_home_first_account")
		return shared, "codex_cli_home_first_account", nil
	}
	if snapshot.Config.DataRoot == "" || !filepath.IsAbs(snapshot.Config.DataRoot) {
		return "", "", enrollmentError(seam.CodeRouteUnavailable, "codex_sign_in_home_unavailable")
	}
	home := filepath.Join(snapshot.Config.DataRoot, codexSignInDirectory, codexHomeName(accountID))
	if err := os.MkdirAll(home, 0o700); err != nil {
		log.Error("codex sign-in home could not be created", "effect", "the Codex sign-in folder was not created; the account change is refused", "module", "config", "account_id", accountID,
			"sign_in_home", home, "cause", "mkdir_failed", "error", err.Error())
		return "", "", enrollmentError(seam.CodeRouteUnavailable, "codex_sign_in_home_unavailable")
	}
	log.Info("codex sign-in home selected", "module", "config", "account_id", accountID, "sign_in_home", home,
		"reason", "own_home_codex_cli_home_in_use", "codex_cli_home_account_id", sharedTaken)
	return filepath.Join(home, "auth.json"), "own_home_codex_cli_home_in_use", nil
}

// codexHomeName is the account's folder name: its identity when that is a
// plain file name, otherwise a stable digest of it.
func codexHomeName(accountID string) string {
	if codexHomeSegment.MatchString(accountID) && accountID != "." && accountID != ".." {
		return accountID
	}
	sum := sha256.Sum256([]byte(accountID))
	return "account-" + hex.EncodeToString(sum[:12])
}
