package credentialsource

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const CodexVendorObserver = credentialauthority.KindCodexVendorObserver

type CodexObserver struct {
	Logger                    *slog.Logger
	RefreshImportedLogin      func(context.Context, string, string) error
	RefreshImportedExecutable func(context.Context, string, string, string) error
	// Logins durably records which ChatGPT login each source used, so a login
	// moved by a Codex CLI re-login is noticed across restarts.
	Logins CodexLoginRecords
}

func (o *CodexObserver) Kind() string { return CodexVendorObserver }

func (o *CodexObserver) Resolve(ctx context.Context, source credentialauthority.SourceRecord) (credentialauthority.ObservedCredential, error) {
	fail := func(reason string) (credentialauthority.ObservedCredential, error) {
		if o != nil && o.Logger != nil {
			o.Logger.Warn("credential source observation held",
				"module", "credential", "receipt", true,
				"source_id", source.SourceID, "account_id", source.AccountID,
				"source_revision", source.Revision, "source_kind", CodexVendorObserver,
				"cause_type", reason)
		}
		return credentialauthority.ObservedCredential{}, codexFailure(reason)
	}
	if ctx == nil || ctx.Err() != nil {
		return fail("source_observation_cancelled")
	}
	if o == nil || source.Kind != CodexVendorObserver ||
		source.Ownership != credentialauthority.OwnershipVendorObserver ||
		!source.Enabled || source.SourceID == "" || source.AccountID == "" ||
		source.Revision <= 0 || source.Locator.Kind != "file" ||
		!filepath.IsAbs(source.Locator.Path) || source.Locator.EnvName != "" ||
		(source.Locator.ExpectedChatGPTAccountID != "" && !boundedAccount(source.Locator.ExpectedChatGPTAccountID)) {
		return fail("explicit_observer_source_required")
	}

	handle := &codexCredential{
		path: source.Locator.Path, accountID: source.AccountID, sourceID: source.SourceID,
		refresh: o.RefreshImportedLogin, refreshExecutable: o.RefreshImportedExecutable,
		expectedVendorAccountID: source.Locator.ExpectedChatGPTAccountID, logger: o.Logger, logins: o.Logins,
	}
	o.observeAtActivation(ctx, source)
	if o.Logger != nil {
		o.Logger.Debug("credential source observed",
			"module", "credential", "source_id", source.SourceID,
			"account_id", source.AccountID, "source_revision", source.Revision,
			"source_kind", CodexVendorObserver,
			"mutation_owner", credentialauthority.OwnershipVendorObserver)
	}
	return credentialauthority.ObservedCredential{
		Handle: handle, EffectiveAuthClass: seam.AuthClassSubscriptionOAuth,
		Outcome:        seam.CredentialResolved,
		StableIdentity: false, MutationOwner: credentialauthority.OwnershipVendorObserver,
	}, nil
}

type codexDocument struct {
	AuthMode string          `json:"auth_mode"`
	APIKey   json.RawMessage `json:"OPENAI_API_KEY"`
	Tokens   *codexTokens    `json:"tokens"`
}

type codexTokens struct {
	AccessToken string `json:"access_token"`
	AccountID   string `json:"account_id"`
}

func parseCodexDocument(data []byte) (string, string, time.Time, error) {
	if reason := codexDocumentRefusal(data); reason != "" {
		return "", "", time.Time{}, errors.New(reason)
	}
	var document codexDocument
	_ = json.Unmarshal(data, &document)
	if !boundedSecret(document.Tokens.AccessToken) ||
		!boundedAccount(document.Tokens.AccountID) {
		return "", "", time.Time{}, errors.New("codex_token_shape_invalid")
	}
	claimAccount, expires, ok := validateCodexJWT(document.Tokens.AccessToken)
	if !ok {
		return "", "", time.Time{}, errors.New("codex_token_invalid")
	}
	if claimAccount != "" && claimAccount != document.Tokens.AccountID {
		return "", "", time.Time{}, errors.New("codex_token_invalid")
	}
	if err := validateAccountClaims(document.Tokens.AccessToken, document.Tokens.AccountID); err != nil {
		return "", "", time.Time{}, err
	}
	return document.Tokens.AccessToken, document.Tokens.AccountID, expires, nil
}

// codexDocumentRefusal names why a Codex auth.json holds no usable ChatGPT
// sign-in, one closed reason per condition so the user is told the truth.
func codexDocumentRefusal(data []byte) string {
	var document codexDocument
	if len(data) == 0 || json.Unmarshal(data, &document) != nil {
		return "codex_document_unreadable"
	}
	apiKey := nonNull(document.APIKey)
	switch {
	case document.Tokens == nil && (document.AuthMode == "apikey" || apiKey):
		return "codex_signin_api_key" // signed in with an API key, not ChatGPT
	case document.Tokens == nil:
		return "codex_tokens_missing"
	case apiKey:
		return "codex_api_key_with_tokens"
	case document.AuthMode != "chatgpt":
		return "codex_signin_mode_unrecognized"
	}
	return ""
}

func nonNull(raw json.RawMessage) bool {
	return len(raw) != 0 && strings.TrimSpace(string(raw)) != "null"
}

func validateCodexJWT(token string) (string, time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || len(parts[0]) == 0 || len(parts[1]) == 0 ||
		len(parts[2]) == 0 || len(token) > seam.MaxCodexAccessTokenBytes {
		return "", time.Time{}, false
	}
	if _, ok := decodeJSONObject(parts[0]); !ok || !validJWTPart(parts[2]) {
		return "", time.Time{}, false
	}
	payload, ok := decodeJSONObject(parts[1])
	if !ok {
		return "", time.Time{}, false
	}
	exp, valid := integralClaim(payload, "exp")
	if !valid || exp <= 0 {
		return "", time.Time{}, false
	}
	var account string
	if value, present, valid := optionalStringClaim(payload, "account_id"); !valid {
		return "", time.Time{}, false
	} else if present {
		account = value
	}
	return account, time.Unix(exp, 0).UTC(), true
}
func validateAccountClaims(token, expected string) error {
	parts := strings.Split(token, ".")
	payload, ok := decodeJSONObject(parts[1])
	if !ok {
		return errors.New("codex_token_invalid")
	}
	claims := []map[string]json.RawMessage{payload}
	if raw, present := payload["https://api.openai.com/auth"]; present {
		var nested map[string]json.RawMessage
		if json.Unmarshal(raw, &nested) != nil || nested == nil {
			return errors.New("codex_account_claim_invalid")
		}
		claims = append(claims, nested)
	}
	for _, object := range claims {
		for _, name := range []string{"account_id", "chatgpt_account_id"} {
			value, present, valid := optionalStringClaim(object, name)
			if !valid || present && value != expected {
				return errors.New("codex_account_claim_invalid")
			}
		}
	}
	return nil
}

func validJWTPart(segment string) bool {
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	return err == nil && len(raw) > 0
}

func decodeJSONObject(segment string) (map[string]json.RawMessage, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil || len(raw) == 0 {
		return nil, false
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return nil, false
	}
	return object, true
}

func integralClaim(object map[string]json.RawMessage, name string) (int64, bool) {
	raw, present := object[name]
	if !present || len(raw) == 0 || raw[0] == '\x22' {
		return 0, false
	}
	var number json.Number
	if json.Unmarshal(raw, &number) != nil {
		return 0, false
	}
	value, err := number.Int64()
	return value, err == nil
}

func optionalStringClaim(object map[string]json.RawMessage, name string) (string, bool, bool) {
	raw, present := object[name]
	if !present {
		return "", false, true
	}
	var value string
	if json.Unmarshal(raw, &value) != nil || value == "" || !boundedAccount(value) {
		return "", true, false
	}
	return value, true, true
}

func boundedSecret(value string) bool {
	return value != "" && len(value) <= seam.MaxCodexAccessTokenBytes && utf8.ValidString(value) &&
		strings.IndexFunc(value, unicode.IsControl) < 0
}

func boundedAccount(value string) bool {
	return value != "" && len(value) <= 256 && utf8.ValidString(value) &&
		strings.IndexFunc(value, unicode.IsControl) < 0
}

func codexFailure(reason string) error {
	message := "The selected Codex credential source is unavailable at use. No alternate credential was selected."
	if strings.HasPrefix(reason, "codex_auth_") {
		message = "Codex protocol authentication could not complete. No alternate credential was selected."
	}
	if specific, ok := codexFailureMessages[reason]; ok {
		message = specific
	}

	return seam.TypedError{
		Code: seam.CodeCredentialUnavailable, Phase: seam.PhaseCredential,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message: message, UnderlyingCause: seam.UnderlyingCause{
			Source: "credentialsource.codex", Type: boundedReason(reason),
		},
	}
}

func boundedReason(reason string) string {
	if reason == "" || len(reason) > 64 || strings.IndexFunc(reason, unicode.IsControl) >= 0 {
		return "credential_source_failure"
	}
	return reason
}

// codexFailureMessages names the causes an operator can act on, so the
// account's Admin row and a refused send say what to do instead of a summary.
var codexFailureMessages = map[string]string{
	credentialReadFileMissing:    "This Codex account is not signed in yet: its sign-in file does not exist. In Admin > Providers, open the account and choose Sign in. No other account was used.",
	"codex_document_unavailable": "This Codex account's sign-in file does not hold a ChatGPT login (it may be signed in with an API key). In Admin > Providers, choose Sign in on the account and sign in with ChatGPT. No other account was used.",
	"codex_account_changed":      "This Codex account's sign-in now belongs to a different ChatGPT account than the one its session started with. No request was sent on the other account. Sign in again with the original ChatGPT account, or send again to start a session on the new login.",
}

var _ credentialauthority.SourceAdapter = (*CodexObserver)(nil)
