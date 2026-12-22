package sso

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Vault seals the refresh token at rest (internal/sealedfile satisfies it).
// Read returns an error satisfying errors.Is(err, os.ErrNotExist) when empty.
type Vault interface {
	Read() ([]byte, error)
	Write(plain []byte) error
	Remove() error
}

// Opener opens the provider's authorize URL in a secure browser tab, so the
// provider's session cookie lands in the secure cookie jar.
type Opener func(ctx context.Context, url string) error

// Config wires an Authority. Vault nil means the refresh token cannot be
// sealed (VaultError says why): the session then lives in memory only, and
// nothing is written in plain text.
type Config struct {
	Store      *Store
	Vault      Vault
	VaultError error
	Open       Opener
	HTTP       *http.Client
	Now        func() time.Time
	Lifetime   context.Context
	Log        *slog.Logger
}

// Authority is the one identity authority. Network calls run outside mu;
// mu guards the state below, which every reader copies before use.
type Authority struct {
	cfg  Config
	log  *slog.Logger
	http *http.Client
	now  func() time.Time

	vaultMu sync.Mutex // orders sealed-file writes; never held with mu

	mu         sync.Mutex
	providers  map[string]*providerEntry // by issuer
	pending    *pendingSignIn
	loops      map[*loopback]struct{} // live redirect listeners
	session    *session
	restoring  bool
	cause      string // why the last sign-in, refresh or session failed or ended
	persistErr string // why the last refresh token could not be sealed, "" when it was
	gen        uint64 // bumped on every session change; async work compares it
	timer      *time.Timer
	// expiryTimer ends the session at its ID token's exact expiry (armExpiryLocked).
	expiryTimer *time.Timer
	sink        atomic.Pointer[stateSinkBox]
	endSink     atomic.Pointer[sessionEndBox]
	endingHook  atomic.Pointer[sessionEndingBox]
}

type providerEntry struct {
	provider
	keys *keySet
}

func New(cfg Config) *Authority {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Lifetime == nil {
		cfg.Lifetime = context.Background()
	}
	a := &Authority{cfg: cfg, log: log.With(seam.LogKeyModule, string(seam.ModuleSSO)), http: cfg.HTTP, now: cfg.Now,
		providers: map[string]*providerEntry{}, loops: map[*loopback]struct{}{}}
	if cfg.Store != nil {
		cfg.Store.onRefresh(a.policyRefreshed)
	}
	if cfg.Vault == nil {
		a.log.Warn("sso: refresh token cannot be sealed; sessions end when Gormlin exits", "effect", "the sign-in session ends when Gormlin exits and must be repeated at next start", "receipt", true,
			"cause", errorText(cfg.VaultError))
	}
	return a
}

// Policy reads the validated secure_browsing settings.
func (a *Authority) Policy() (Policy, error) { return a.cfg.Store.Policy() }

// providerFor returns the discovered provider for issuer, fetching discovery
// when it is absent or older than discoveryTTL. It never holds mu while
// fetching.
func (a *Authority) providerFor(ctx context.Context, issuer string) (*providerEntry, error) {
	a.mu.Lock()
	entry := a.providers[issuer]
	a.mu.Unlock()
	if entry != nil && a.now().Sub(entry.fetched) < discoveryTTL {
		return entry, nil
	}
	started := a.now()
	p, err := discover(ctx, a.http, issuer, started)
	if err != nil {
		a.log.Warn("sso: discovery failed", "issuer", issuer, "duration_ms", a.now().Sub(started).Milliseconds(), "error", err.Error())
		return nil, err
	}
	fresh := &providerEntry{provider: p, keys: newKeySet(a.http, p.jwksURI)}
	if entry != nil && entry.jwksURI == p.jwksURI {
		fresh.keys = entry.keys // keep cached keys; lookup refetches on an unknown kid
	}
	a.mu.Lock()
	a.providers[issuer] = fresh
	a.mu.Unlock()
	a.log.Debug("sso: discovery", "issuer", issuer, "authorization_origin", originText(p.authorization),
		"token_origin", originText(p.token), "duration_ms", a.now().Sub(started).Milliseconds())
	return fresh, nil
}

// Save validates and writes the settings. A changed issuer or client ID ends
// the session and any pending sign-in: they belong to the old provider.
func (a *Authority) Save(ctx context.Context, settings Settings) error {
	saved, previous, err := a.cfg.Store.Save(settings)
	if err != nil {
		a.log.Warn("sso: settings refused", "error", err.Error())
		return err
	}
	changed := saved.issuer != previous.issuer || saved.clientID != previous.clientID
	a.log.Info("sso.settings.saved", "receipt", true, "issuer", saved.issuer, "configured", saved.Configured(),
		"roles", len(saved.roles), "provider_changed", changed)
	if changed {
		a.CancelSignIn("config_changed")
		a.SignOut(ctx, "config_changed")
	}
	return nil
}

// subjectRef is the identity in logs: 12 hex characters of sha256(oid), or of
// sub when the provider sends no oid.
func subjectRef(c idClaims) string {
	id := c.ObjectID
	if id == "" {
		id = "sub:" + c.Subject
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])[:12]
}

func originText(rawURL string) string {
	o, err := OriginOf(rawURL)
	if err != nil {
		return "invalid"
	}
	return o.String()
}

func errorText(err error) string {
	if err == nil {
		return "no vault configured"
	}
	return err.Error()
}

// causeOf is the stable code of a failure, for the receipt's cause field.
func causeOf(err error) string {
	var token *TokenError
	if errors.As(err, &token) {
		return token.Cause
	}
	return err.Error()
}
