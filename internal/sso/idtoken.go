package sso

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	maxIDTokenBytes = 64 << 10
	// ClockSkew is the tolerance on exp and nbf.
	ClockSkew = 5 * time.Minute
)

// TokenError is a rejected ID token. Cause is a stable snake_case code for
// receipts and Admin; Detail never contains token, nonce or identity values.
type TokenError struct{ Cause, Detail string }

func (e *TokenError) Error() string { return e.Cause + ": " + e.Detail }

func reject(cause, format string, args ...any) error {
	return &TokenError{Cause: cause, Detail: fmt.Sprintf(format, args...)}
}

// idClaims are the verified claims this package keeps. Name and
// PreferredUsername are display-only and never logged.
type idClaims struct {
	Subject           string
	ObjectID          string
	Name              string
	PreferredUsername string
	Roles             []string
	Expiry            time.Time
}

// verifyParams are the expectations for one ID token.
type verifyParams struct {
	issuer   string
	clientID string
	// nonce is the sign-in request's nonce. requireNonce (a sign-in) demands
	// it; a refreshed token may omit nonce but, if present, it must match
	// (OIDC Core 12.2).
	nonce        string
	requireNonce bool
	subject      string // a refreshed token's sub must equal the session's
	now          time.Time
}

// verifyIDToken checks an ID token: RS256 only, signed by a key from the
// provider's JWKS, then iss, aud (and azp), exp/nbf within ClockSkew, nonce
// and sub. No claim is read before the signature verifies.
func verifyIDToken(ctx context.Context, keys *keySet, raw string, p verifyParams) (idClaims, error) {
	if raw == "" || len(raw) > maxIDTokenBytes {
		return idClaims{}, reject("id_token_malformed", "token is empty or larger than %d bytes", maxIDTokenBytes)
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return idClaims{}, reject("id_token_malformed", "token has %d parts, not 3", len(parts))
	}
	headerJSON, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	payloadJSON, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	signature, err3 := base64.RawURLEncoding.DecodeString(parts[2])
	if err := errors.Join(err1, err2, err3); err != nil {
		return idClaims{}, reject("id_token_malformed", "a part is not unpadded base64url")
	}
	var header struct {
		Alg  string          `json:"alg"`
		Kid  string          `json:"kid"`
		Typ  string          `json:"typ"`
		Crit json.RawMessage `json:"crit"`
	}
	if json.Unmarshal(headerJSON, &header) != nil {
		return idClaims{}, reject("id_token_malformed", "header is not a JSON object")
	}
	if header.Alg != "RS256" {
		return idClaims{}, reject("id_token_alg", "alg %.32q is not RS256", header.Alg)
	}
	if header.Crit != nil {
		return idClaims{}, reject("id_token_malformed", "critical header extensions are not supported")
	}
	if header.Typ != "" && !strings.EqualFold(header.Typ, "JWT") {
		return idClaims{}, reject("id_token_malformed", "typ %.32q is not JWT", header.Typ)
	}
	if header.Kid == "" {
		return idClaims{}, reject("unknown_kid", "header names no kid")
	}
	key, _, err := keys.lookup(ctx, header.Kid)
	if errors.Is(err, errUnknownKID) {
		return idClaims{}, reject("unknown_kid", "kid %.64q is not in the provider's key set, after one refetch", header.Kid)
	}
	if err != nil {
		return idClaims{}, reject("jwks_unavailable", "%v", err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) != nil {
		return idClaims{}, reject("id_token_signature", "signature does not verify with key %.64q", header.Kid)
	}
	return checkClaims(payloadJSON, p)
}

type rawClaims struct {
	Iss               string          `json:"iss"`
	Sub               string          `json:"sub"`
	Aud               json.RawMessage `json:"aud"`
	Azp               string          `json:"azp"`
	Exp               *json.Number    `json:"exp"`
	Nbf               *json.Number    `json:"nbf"`
	Nonce             *string         `json:"nonce"`
	Oid               string          `json:"oid"`
	Name              string          `json:"name"`
	PreferredUsername string          `json:"preferred_username"`
	Roles             json.RawMessage `json:"roles"`
}

func checkClaims(payload []byte, p verifyParams) (idClaims, error) {
	var c rawClaims
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	if decoder.Decode(&c) != nil {
		return idClaims{}, reject("id_token_malformed", "payload is not a JSON object of the expected claim types")
	}
	if c.Iss != p.issuer {
		return idClaims{}, reject("id_token_issuer", "iss %.256q does not equal the configured issuer %q", c.Iss, p.issuer)
	}
	if err := checkAudience(c.Aud, c.Azp, p.clientID); err != nil {
		return idClaims{}, err
	}
	if c.Exp == nil {
		return idClaims{}, reject("id_token_expired", "token has no exp")
	}
	exp, err := numericDate(*c.Exp)
	if err != nil {
		return idClaims{}, reject("id_token_malformed", "exp: %v", err)
	}
	if !p.now.Before(exp.Add(ClockSkew)) {
		return idClaims{}, reject("id_token_expired", "expired at %s (now %s, skew %s)", exp.UTC().Format(time.RFC3339), p.now.UTC().Format(time.RFC3339), ClockSkew)
	}
	if c.Nbf != nil {
		nbf, err := numericDate(*c.Nbf)
		if err != nil {
			return idClaims{}, reject("id_token_malformed", "nbf: %v", err)
		}
		if p.now.Add(ClockSkew).Before(nbf) {
			return idClaims{}, reject("id_token_not_yet_valid", "not valid before %s (now %s, skew %s)", nbf.UTC().Format(time.RFC3339), p.now.UTC().Format(time.RFC3339), ClockSkew)
		}
	}
	switch {
	case p.requireNonce && c.Nonce == nil:
		return idClaims{}, reject("id_token_nonce", "token has no nonce")
	case c.Nonce != nil && (p.nonce == "" || subtle.ConstantTimeCompare([]byte(*c.Nonce), []byte(p.nonce)) != 1):
		return idClaims{}, reject("id_token_nonce", "nonce does not match the sign-in request")
	}
	if c.Sub == "" {
		return idClaims{}, reject("id_token_subject", "token has no sub")
	}
	if p.subject != "" && c.Sub != p.subject {
		return idClaims{}, reject("id_token_subject", "sub differs from the signed-in session's")
	}
	roles := []string{}
	if len(c.Roles) > 0 && string(c.Roles) != "null" && json.Unmarshal(c.Roles, &roles) != nil {
		return idClaims{}, reject("id_token_malformed", "roles is not an array of strings")
	}
	return idClaims{Subject: c.Sub, ObjectID: c.Oid, Name: c.Name, PreferredUsername: c.PreferredUsername, Roles: roles, Expiry: exp}, nil
}

// checkAudience: aud is the client ID, or an array holding exactly it. azp,
// when present, must also be the client ID (OIDC Core 3.1.3.7).
func checkAudience(aud json.RawMessage, azp, clientID string) error {
	var one string
	var many []string
	switch {
	case json.Unmarshal(aud, &one) == nil:
		many = []string{one}
	case json.Unmarshal(aud, &many) == nil:
	default:
		return reject("id_token_audience", "aud is missing or not a string")
	}
	if len(many) != 1 || many[0] != clientID {
		return reject("id_token_audience", "aud %.256q is not exactly the configured client ID", strings.Join(many, ","))
	}
	if azp != "" && azp != clientID {
		return reject("id_token_audience", "azp %.256q is not the configured client ID", azp)
	}
	return nil
}

func numericDate(n json.Number) (time.Time, error) {
	f, err := n.Float64()
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 1<<40 {
		return time.Time{}, fmt.Errorf("%q is not a NumericDate", n.String())
	}
	sec, frac := math.Modf(f)
	return time.Unix(int64(sec), int64(frac*1e9)), nil
}
