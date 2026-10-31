package providerhost

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
)

// maxExpiryFileBytes bounds the sign-in file read for an expiry; the files are
// a few KB, so a larger one is reported rather than parsed.
const maxExpiryFileBytes = 1 << 20

// signInAccessExpiry reads when a sign-in file's current access token stops
// being accepted. Only the expiry is taken: the Claude Code file records
// expiresAt (Unix ms) beside its OAuth record, and a Codex ChatGPT login holds
// an access-token JWT whose exp claim is read without verifying it. Neither
// file records a refresh-token expiry, so none is reported. Token text is
// never returned or logged. A file that cannot be read or has no expiry
// returns the cause so Admin can show it.
func signInAccessExpiry(kind, path string) (time.Time, error) {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}, err
	}
	if info.Size() > maxExpiryFileBytes {
		return time.Time{}, fmt.Errorf("sign-in file is %d bytes, over the %d byte read bound", info.Size(), maxExpiryFileBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, err
	}
	switch kind {
	case credentialauthority.KindAnthropicVendorObserver:
		var file struct {
			OAuth *struct {
				ExpiresAt int64 `json:"expiresAt"`
			} `json:"claudeAiOauth"`
		}
		if err := json.Unmarshal(data, &file); err != nil {
			return time.Time{}, fmt.Errorf("sign-in file is not valid JSON: %w", err)
		}
		if file.OAuth == nil || file.OAuth.ExpiresAt <= 0 {
			return time.Time{}, errors.New("sign-in file records no OAuth expiry")
		}
		return time.UnixMilli(file.OAuth.ExpiresAt).UTC(), nil
	case credentialauthority.KindCodexVendorObserver:
		var file struct {
			Tokens struct {
				AccessToken string `json:"access_token"`
			} `json:"tokens"`
		}
		if err := json.Unmarshal(data, &file); err != nil {
			return time.Time{}, fmt.Errorf("sign-in file is not valid JSON: %w", err)
		}
		return jwtExpiry(file.Tokens.AccessToken)
	}
	return time.Time{}, fmt.Errorf("source kind %q has no known expiry", kind)
}

func jwtExpiry(token string) (time.Time, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, errors.New("sign-in file holds no access token with an expiry")
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}, errors.New("access token payload is not readable")
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp <= 0 {
		return time.Time{}, errors.New("access token carries no expiry claim")
	}
	return time.Unix(claims.Exp, 0).UTC(), nil
}

func (r *Resources) logExpiry(credentialID, kind, state string, cause error) {
	if r.log == nil {
		return
	}
	r.log.Debug("provider.credential.expiry", "module", "providerhost", "credential_reference_id", credentialID,
		"source_kind", kind, "state", state, "cause", cause.Error())
}
