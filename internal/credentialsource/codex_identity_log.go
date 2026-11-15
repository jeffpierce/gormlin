package credentialsource

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"path/filepath"
	"sync"
	"time"
)

// codexIdentities is the in-process fallback used only when the host gave no
// durable CodexLoginRecords: it can notice a moved or shared login within one
// run, never across a restart. Only fingerprints are kept.
var codexIdentities = struct {
	mu       sync.Mutex
	bySource map[string]string
	byVendor map[string]string
}{bySource: map[string]string{}, byVendor: map[string]string{}}

// codexVendorFingerprint is a short, stable, non-reversible label for one
// ChatGPT account identifier. The identifier itself is never logged.
func codexVendorFingerprint(vendorAccount string) string {
	sum := sha256.Sum256([]byte("gormlin.codex.vendor-account\x00" + vendorAccount))
	return hex.EncodeToString(sum[:6])
}

// observeVendorIdentity records which ChatGPT login this Codex account's
// process is about to use, from which sign-in home.
func (c *codexCredential) observeVendorIdentity(vendorAccount string, expires time.Time) {
	logger := c.logger
	if logger == nil {
		logger = slog.Default()
	}
	fingerprint := codexVendorFingerprint(vendorAccount)
	home := filepath.Dir(c.path)
	logger.Info("codex sign-in observed", "module", "credential", "source_id", c.sourceID, "account_id", c.accountID,
		"sign_in_home", home, "vendor_account_fp", fingerprint, "token_expires_at", expires.UTC().Format(time.RFC3339), "stage", codexObserveProcess)
	recordCodexLogin(logger, c.logins, CodexLoginObservation{SourceID: c.sourceID, AccountID: c.accountID, SignInHome: home,
		State: CodexSignInChatGPT, LoginFP: fingerprint, Stage: codexObserveProcess, At: time.Now().UTC()})
}

// recordCodexLogin applies one observation to the durable records and warns
// when the source's ChatGPT login changed since it was last recorded (across
// restarts) or is the same login another Gormlin Codex account uses.
func recordCodexLogin(logger *slog.Logger, records CodexLoginRecords, obs CodexLoginObservation) {
	if logger == nil {
		logger = slog.Default()
	}
	var record CodexLoginRecord
	durable := false
	if records != nil {
		saved, err := records.ObserveCodexLogin(obs)
		if err != nil {
			warnTransition(logger, "codex-login-record:"+obs.SourceID, "login_record_write_failed", "codex login record could not be saved; a login change after a restart may go unnoticed",
				"module", "credential",
				"source_id", obs.SourceID, "account_id", obs.AccountID, "stage", obs.Stage, "cause", "login_record_write_failed", "effect", "a Codex login change after a restart may go unnoticed")
		} else {
			record, durable = saved, true
			noteRecovered(logger, "codex-login-record:"+obs.SourceID, "codex login record persistence recovered",
				"module", "credential", "source_id", obs.SourceID, "account_id", obs.AccountID, "stage", obs.Stage)
		}
	}
	if obs.State != CodexSignInChatGPT || obs.LoginFP == "" {
		return
	}
	if !durable {
		record = memoryCodexLogin(obs)
	}
	if record.ChangedNow {
		logger.Warn("codex sign-in now belongs to a different ChatGPT account", "effect", "the account now uses a different ChatGPT login than last recorded", "module", "credential", "receipt", true,
			"source_id", obs.SourceID, "account_id", obs.AccountID, "sign_in_home", obs.SignInHome, "stage", obs.Stage,
			"prior_vendor_account_fp", record.PreviousLoginFP, "vendor_account_fp", obs.LoginFP, "durable", durable)
	}
	for _, other := range record.SharedWith {
		warnTransition(logger, "codex-shared-login:"+obs.SourceID+":"+other, obs.LoginFP, "two Gormlin Codex accounts use the same ChatGPT login",
			"module", "credential", "source_id", obs.SourceID,
			"account_id", obs.AccountID, "other_source_id", other, "sign_in_home", obs.SignInHome, "vendor_account_fp", obs.LoginFP, "stage", obs.Stage, "effect", "both accounts draw on one ChatGPT subscription and one sign-in")
	}
}

func memoryCodexLogin(obs CodexLoginObservation) CodexLoginRecord {
	codexIdentities.mu.Lock()
	defer codexIdentities.mu.Unlock()
	prior := codexIdentities.bySource[obs.SourceID]
	codexIdentities.bySource[obs.SourceID] = obs.LoginFP
	other := codexIdentities.byVendor[obs.LoginFP]
	codexIdentities.byVendor[obs.LoginFP] = obs.SourceID
	out := CodexLoginRecord{LoginFP: obs.LoginFP, PreviousLoginFP: prior, ChangedNow: prior != "" && prior != obs.LoginFP}
	if other != "" && other != obs.SourceID {
		out.SharedWith = []string{other}
	}
	return out
}
