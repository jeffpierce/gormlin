package credentialsource

import (
	"encoding/binary"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
)

// anthropicSourceIdentityProjection names the exact projection of the sign-in
// file source that produces this observer's fingerprint input. It appears in the
// observation receipt so a fingerprint change is explicable from the log without
// reading this file.
const anthropicSourceIdentityProjection = "anthropic.signin-file-source.v1"

// anthropicSourceIdentityDomain keeps this projection's input from colliding with
// any other observer's input under the same fingerprint key.
const anthropicSourceIdentityDomain = "gormlin/credentialsource/" + anthropicSourceIdentityProjection

// anthropicSourceIdentityInput projects the enrolled SOURCE's own identity - the
// internal account it belongs to, its opaque source id, and its exact absolute
// sign-in file path - into the authority's fingerprint input.
//
// Ruling B (2026-09-21): the local Claude credentials file is trusted and this
// host reads it at each use, so the token inside it is not this credential's
// identity - the enrolled file is. Rotation therefore leaves the fingerprint
// unchanged, the selected generation stays put, and no requalification is
// required. Precedent in this package for fingerprinting stable identity and
// deliberately excluding the secret: ollama_relay_observer.go and
// provider_http.go.
//
// Two different Anthropic accounts cannot collapse onto one generation, which is
// what provider-credential-reference-ownership.v1.md forbids: the internal
// account id and the opaque source id are both in the input, and a source is
// enrolled per account. The source revision is deliberately absent - the
// authority fences that separately (prepare_observe.go compares
// selected.SourceRevision), and including it would turn an unrelated source-row
// bump into a generation bump.
//
// No token material, no file body, and no expiry is in the returned bytes. The
// authority still wipes them as PrivateFingerprintInput.
func anthropicSourceIdentityInput(source credentialauthority.SourceRecord) []byte {
	parts := [][]byte{
		[]byte(anthropicSourceIdentityDomain),
		[]byte(source.AccountID),
		[]byte(source.SourceID),
		[]byte(source.Locator.Kind),
		[]byte(source.Locator.Path),
	}
	size := 0
	for _, part := range parts {
		size += 8 + len(part)
	}
	input := make([]byte, 0, size)
	for _, part := range parts {
		input = appendLengthPrefixed(input, part)
	}
	return input
}

// appendLengthPrefixed keeps each field's boundary explicit, so no two different
// field splits can produce the same bytes.
func appendLengthPrefixed(dst, value []byte) []byte {
	var prefix [8]byte
	binary.BigEndian.PutUint64(prefix[:], uint64(len(value)))
	dst = append(dst, prefix[:]...)
	return append(dst, value...)
}
