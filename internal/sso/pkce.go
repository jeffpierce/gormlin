package sso

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

// randomToken is 32 bytes from crypto/rand, unpadded base64url (43 characters):
// a PKCE code verifier (RFC 7636 4.1), a state or a nonce.
func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error (Go 1.24+)
	return base64.RawURLEncoding.EncodeToString(b)
}

// challengeS256 is BASE64URL(SHA256(verifier)) (RFC 7636 4.2).
func challengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
