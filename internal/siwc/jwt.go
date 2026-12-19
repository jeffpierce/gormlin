package siwc

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"
)

type jwtHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}
type jwtClaims struct {
	Iss   string          `json:"iss"`
	Sub   string          `json:"sub"`
	Aud   json.RawMessage `json:"aud"`
	Exp   int64           `json:"exp"`
	Nbf   int64           `json:"nbf"`
	Nonce string          `json:"nonce"`
}
type jwks struct {
	Keys []struct {
		Kty string `json:"kty"`
		Use string `json:"use"`
		Alg string `json:"alg"`
		Kid string `json:"kid"`
		N   string `json:"n"`
		E   string `json:"e"`
	} `json:"keys"`
}

func (c client) verifyID(ctx context.Context, token, clientID, nonce string) (string, error) {
	if len(token) > 16384 || token == "" {
		return "", errors.New("siwc: invalid ID token length")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", errors.New("siwc: malformed ID token")
	}
	decode := func(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }
	hraw, err := decode(parts[0])
	if err != nil {
		return "", errors.New("siwc: malformed ID token header")
	}
	var h jwtHeader
	if len(hraw) > 2048 || json.Unmarshal(hraw, &h) != nil || h.Alg != "RS256" || h.Kid == "" {
		return "", errors.New("siwc: unsupported ID token header")
	}
	payload, err := decode(parts[1])
	if err != nil {
		return "", errors.New("siwc: malformed ID token payload")
	}
	var claims jwtClaims
	if len(payload) > 8192 || json.Unmarshal(payload, &claims) != nil {
		return "", errors.New("siwc: malformed ID token claims")
	}
	sig, err := decode(parts[2])
	if err != nil {
		return "", errors.New("siwc: malformed ID token signature")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.jwks, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("siwc: JWKS fetch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("siwc: JWKS HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if err != nil {
		return "", fmt.Errorf("siwc: JWKS read: %w", err)
	}
	var keys jwks
	if json.Unmarshal(b, &keys) != nil || len(keys.Keys) > 64 {
		return "", errors.New("siwc: malformed JWKS")
	}
	count := 0
	for _, k := range keys.Keys {
		if k.Kid != h.Kid || k.Kty != "RSA" || k.Use != "" && k.Use != "sig" || k.Alg != "" && k.Alg != "RS256" {
			continue
		}
		count++
		nb, e1 := decode(k.N)
		eb, e2 := decode(k.E)
		if e1 != nil || e2 != nil || len(nb) < 256 || len(nb) > 1024 || len(eb) == 0 || len(eb) > 4 {
			return "", errors.New("siwc: invalid signing key")
		}
		n := new(big.Int).SetBytes(nb)
		e := int(new(big.Int).SetBytes(eb).Int64())
		if e < 3 || e%2 == 0 {
			return "", errors.New("siwc: invalid signing exponent")
		}
		hash := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if rsa.VerifyPKCS1v15(&rsa.PublicKey{N: n, E: e}, crypto.SHA256, hash[:], sig) != nil {
			return "", errors.New("siwc: invalid ID token signature")
		}
	}
	if count != 1 {
		return "", errors.New("siwc: signing key missing or ambiguous")
	}
	if claims.Iss != issuer || claims.Sub == "" || claims.Exp <= time.Now().Unix() || claims.Nbf > time.Now().Unix() {
		return "", errors.New("siwc: invalid ID token identity or lifetime")
	}
	var aud string
	if json.Unmarshal(claims.Aud, &aud) == nil {
		if aud != clientID {
			return "", errors.New("siwc: ID token audience mismatch")
		}
	} else {
		var list []string
		if json.Unmarshal(claims.Aud, &list) != nil || len(list) != 1 || list[0] != clientID {
			return "", errors.New("siwc: ID token audience mismatch")
		}
	}
	if nonce != "" && claims.Nonce != nonce {
		return "", errors.New("siwc: ID token nonce mismatch")
	}
	return claims.Sub, nil
}
