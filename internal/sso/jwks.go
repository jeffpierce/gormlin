package sso

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"sync"
)

const minRSABits = 2048

// errUnknownKID is the verifier's cause when the token names a key the
// provider's key set does not hold, even after one refetch.
var errUnknownKID = errors.New("unknown_kid")

// keySet caches one provider's RSA signing keys by kid. lookup refetches at
// most once per call when the kid is unknown (the provider rotated keys).
type keySet struct {
	client *http.Client
	uri    string

	mu   sync.Mutex
	keys map[string]*rsa.PublicKey
}

func newKeySet(client *http.Client, uri string) *keySet {
	return &keySet{client: client, uri: uri}
}

// lookup returns the key for kid; refetched reports whether it fetched.
func (k *keySet) lookup(ctx context.Context, kid string) (key *rsa.PublicKey, refetched bool, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if key := k.keys[kid]; key != nil {
		return key, false, nil
	}
	keys, err := fetchKeys(ctx, k.client, k.uri)
	if err != nil {
		return nil, true, err
	}
	k.keys = keys
	if key := k.keys[kid]; key != nil {
		return key, true, nil
	}
	return nil, true, errUnknownKID
}

type jwkSet struct {
	Keys []jwk `json:"keys"`
}

type jwk struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// fetchKeys reads the JWKS and keeps the RSA signature keys usable for RS256.
// Other keys (EC, encryption, another alg) are skipped, not errors.
func fetchKeys(ctx context.Context, client *http.Client, uri string) (map[string]*rsa.PublicKey, error) {
	var set jwkSet
	if err := getJSON(ctx, client, uri, &set); err != nil {
		return nil, fmt.Errorf("jwks: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, key := range set.Keys {
		if key.Kty != "RSA" || key.Kid == "" || key.Use != "" && key.Use != "sig" || key.Alg != "" && key.Alg != "RS256" {
			continue
		}
		pub, err := rsaKey(key.N, key.E)
		if err != nil {
			return nil, fmt.Errorf("jwks: key %q: %w", key.Kid, err)
		}
		keys[key.Kid] = pub
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("jwks: %s holds no RSA signing keys", uri)
	}
	return keys, nil
}

func rsaKey(n64, e64 string) (*rsa.PublicKey, error) {
	nb, err := base64.RawURLEncoding.DecodeString(n64)
	if err != nil || len(nb) == 0 {
		return nil, fmt.Errorf("modulus is not base64url")
	}
	eb, err := base64.RawURLEncoding.DecodeString(e64)
	if err != nil || len(eb) == 0 || len(eb) > 4 {
		return nil, fmt.Errorf("exponent is not a base64url integer of at most 4 bytes")
	}
	n := new(big.Int).SetBytes(nb)
	if n.BitLen() < minRSABits {
		return nil, fmt.Errorf("modulus is %d bits; at least %d are required", n.BitLen(), minRSABits)
	}
	e := 0
	for _, b := range eb {
		e = e<<8 | int(b)
	}
	if e < 3 || e%2 == 0 {
		return nil, fmt.Errorf("exponent %d is not an odd integer of at least 3", e)
	}
	return &rsa.PublicKey{N: n, E: e}, nil
}
